package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"golang.org/x/sync/singleflight"

	"trade-hub/internal/broker"
	"trade-hub/internal/database"
	"trade-hub/internal/response"
)

const (
	loginTimeout   = 15 * time.Second
	loginGap       = 10 * time.Minute
	loginRetry     = time.Minute
	refusedPause   = time.Hour
	loginRequired  = "Log in to your broker account to continue."
	maxDailyLogins = 5
	maxAccountTag  = 40
)

var ist = time.FixedZone("IST", 5*3600+30*60)

var userIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type Service struct {
	repo    *Repository
	vault   *Vault
	brokers broker.Registry
	redis   *redis.Client
	log     *slog.Logger
	logins  singleflight.Group
	changed func(accountID string)
}

func NewService(repo *Repository, vault *Vault, brokers broker.Registry, rdb *redis.Client, log *slog.Logger) *Service {
	return &Service{repo: repo, vault: vault, brokers: brokers, redis: rdb, log: log.With("module", "account")}
}

func (s *Service) Link(ctx context.Context, req LinkRequest) (View, error) {
	clientID := strings.TrimSpace(req.Credentials["client_id"])
	if err := checkUser(req.UserID); err != nil {
		return View{}, err
	}
	switch {
	case clientID == "":
		return View{}, response.New(response.CodeBadRequest, "credentials.client_id is required.")
	case len(req.AccountTag) > maxAccountTag:
		return View{}, response.New(response.CodeBadRequest, fmt.Sprintf("account_tag can be at most %d characters.", maxAccountTag))
	}
	brokerName := strings.ToLower(req.Broker)
	sess, err := s.verify(ctx, brokerName, req.Credentials)
	if err != nil {
		return View{}, err
	}
	now := time.Now().UTC()
	acc := Account{
		ID: bson.NewObjectID(), UserID: req.UserID, Broker: brokerName, ClientID: clientID,
		AccountTag: strings.TrimSpace(req.AccountTag), CreatedAt: now, UpdatedAt: now,
	}
	if acc.Credentials, err = s.seal(acc, req.Credentials); err != nil {
		return View{}, err
	}
	if err := s.repo.Insert(ctx, acc); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return View{}, response.New(response.CodeConflict, "This broker account is already linked.")
		}
		return View{}, err
	}
	s.store(ctx, acc, sess)
	s.log.Info("account linked", "user_id", acc.UserID, "account_id", acc.ID.Hex(), "broker", acc.Broker)
	return s.view(ctx, acc), nil
}

func (s *Service) List(ctx context.Context, userID string) ([]View, error) {
	accounts, err := s.Accounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]View, len(accounts))
	for i, a := range accounts {
		out[i] = s.view(ctx, a)
	}
	return out, nil
}

func (s *Service) Accounts(ctx context.Context, userID string) ([]Account, error) {
	if err := checkUser(userID); err != nil {
		return nil, err
	}
	return s.repo.List(ctx, userID)
}

func (s *Service) Unlink(ctx context.Context, userID, accountID string) error {
	if err := checkUser(userID); err != nil {
		return err
	}
	id, err := parseID(accountID)
	if err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, userID, id); err != nil {
		return notFound(err)
	}
	s.forget(ctx, accountID)
	s.log.Info("account unlinked", "user_id", userID, "account_id", accountID)
	return nil
}

func (s *Service) Update(ctx context.Context, req UpdateRequest) (View, error) {
	if err := checkUser(req.UserID); err != nil {
		return View{}, err
	}
	id, err := parseID(req.AccountID)
	if err != nil {
		return View{}, err
	}
	a, err := s.repo.Find(ctx, req.UserID, id)
	if err != nil {
		return View{}, notFound(err)
	}
	if req.AccountTag == nil && req.IP == nil && req.Credentials == nil {
		return View{}, response.New(response.CodeBadRequest, "Nothing to update.")
	}
	set := bson.M{"updated_at": time.Now().UTC()}
	if req.AccountTag != nil {
		tag := strings.TrimSpace(*req.AccountTag)
		if len(tag) > maxAccountTag {
			return View{}, response.New(response.CodeBadRequest, fmt.Sprintf("account_tag can be at most %d characters.", maxAccountTag))
		}
		a.AccountTag, set["account_tag"] = tag, tag
	}
	ipChanged := false
	if req.IP != nil {
		if *req.IP != broker.IPv4 && *req.IP != broker.IPv6 {
			return View{}, response.New(response.CodeBadRequest, "ip must be ipv4 or ipv6.")
		}
		ipChanged = *req.IP != a.ip()
		a.IP, set["ip"] = *req.IP, *req.IP
	}
	var sess broker.Session
	if req.Credentials != nil {
		if strings.TrimSpace(req.Credentials["client_id"]) != a.ClientID {
			return View{}, response.New(response.CodeBadRequest, "client_id cannot change. Link it as a new account.")
		}
		if sess, err = s.verify(ctx, a.Broker, req.Credentials); err != nil {
			return View{}, err
		}
		if set["credentials"], err = s.seal(a, req.Credentials); err != nil {
			return View{}, err
		}
	}
	if err := s.repo.Update(ctx, req.UserID, id, set); err != nil {
		return View{}, notFound(err)
	}
	if req.Credentials != nil {
		s.forget(ctx, req.AccountID)
		s.store(ctx, a, sess)
	} else if ipChanged && s.changed != nil {
		s.changed(req.AccountID)
	}
	s.log.Info("account updated", "user_id", req.UserID, "account_id", req.AccountID, "credentials", req.Credentials != nil)
	return s.view(ctx, a), nil
}

func (s *Service) verify(ctx context.Context, brokerName string, creds broker.Credentials) (broker.Session, error) {
	b, err := s.brokers.Get(brokerName)
	if err != nil {
		return broker.Session{}, err
	}
	if err := b.Check(creds); err != nil {
		return broker.Session{}, err
	}
	if !b.CanLogin(creds) {
		return broker.Session{}, nil
	}
	loginCtx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	return b.Login(loginCtx, creds)
}

func (s *Service) seal(a Account, creds broker.Credentials) ([]byte, error) {
	plain, err := json.Marshal(creds)
	if err != nil {
		return nil, err
	}
	return s.vault.Seal(plain, s.bind(a))
}

func (s *Service) OnChange(fn func(accountID string)) {
	s.changed = fn
}

func (s *Service) forget(ctx context.Context, accountID string) {
	if s.changed != nil {
		s.changed(accountID)
	}
	s.redis.Del(ctx, database.AccountKeys(accountID)...)
}

func (s *Service) Resolve(ctx context.Context, userID, accountID string) (Account, error) {
	if err := checkUser(userID); err != nil {
		return Account{}, err
	}
	if accountID == "" {
		a, err := s.repo.First(ctx, userID)
		return a, notFound(err)
	}
	id, err := parseID(accountID)
	if err != nil {
		return Account{}, err
	}
	a, err := s.repo.Find(ctx, userID, id)
	return a, notFound(err)
}

func (s *Service) Broker(a Account) (broker.Broker, error) {
	return s.brokers.Get(a.Broker)
}

func (s *Service) WithSession(ctx context.Context, a Account, call func(broker.Broker, broker.Session) error) error {
	b, err := s.Broker(a)
	if err != nil {
		return err
	}
	sess, err := s.session(ctx, a, b)
	if err != nil {
		return err
	}
	sess.IP = a.ip()
	err = call(b, sess)
	if !broker.Is(err, broker.CodeSessionExpired) {
		return err
	}
	s.redis.Del(ctx, sessionKey(a.ID.Hex()))
	if sess, err = s.session(ctx, a, b); err != nil {
		return err
	}
	sess.IP = a.ip()
	return call(b, sess)
}

func (s *Service) session(ctx context.Context, a Account, b broker.Broker) (broker.Session, error) {
	if sess, ok := s.cached(ctx, a); ok {
		return sess, nil
	}
	v, err, _ := s.logins.Do(a.ID.Hex(), func() (any, error) {
		if sess, ok := s.cached(ctx, a); ok {
			return sess, nil
		}
		return s.login(ctx, a, b)
	})
	if err != nil {
		return broker.Session{}, err
	}
	return v.(broker.Session), nil
}

func (s *Service) login(ctx context.Context, a Account, b broker.Broker) (broker.Session, error) {
	id := a.ID.Hex()
	creds, err := s.credentials(a)
	if err != nil {
		return broker.Session{}, err
	}
	if !b.CanLogin(creds) {
		return broker.Session{}, broker.SessionExpired(loginRequired)
	}
	ok, err := s.redis.SetNX(ctx, cooldownKey(id), 1, loginGap).Result()
	if err != nil {
		return broker.Session{}, err
	}
	if !ok {
		return broker.Session{}, broker.SessionExpired("Broker login was tried recently. Try again in a few minutes, or re-link the account if your login details changed.")
	}
	day := dailyKey(id, time.Now())
	count, err := s.redis.Incr(ctx, day).Result()
	if err != nil {
		return broker.Session{}, err
	}
	if count == 1 {
		s.redis.Expire(ctx, day, 24*time.Hour)
	}
	if count > maxDailyLogins {
		s.log.Error("broker login limit reached", "account_id", id, "broker", a.Broker, "limit", maxDailyLogins)
		return broker.Session{}, broker.SessionExpired("Broker login limit for today is reached. It resets tomorrow, or re-link the account.")
	}
	loginCtx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	sess, err := b.Login(loginCtx, creds)
	if err != nil {
		s.log.Warn("broker login failed", "account_id", id, "broker", a.Broker, "err", err)
		pause := loginRetry
		if broker.Is(err, broker.CodeCredentials) {
			pause = refusedPause
		}
		s.redis.Expire(ctx, cooldownKey(id), pause)
		return broker.Session{}, err
	}
	s.store(ctx, a, sess)
	return sess, nil
}

func (s *Service) credentials(a Account) (broker.Credentials, error) {
	plain, err := s.vault.Open(a.Credentials, s.bind(a))
	if err != nil {
		return nil, fmt.Errorf("open credentials: %w", err)
	}
	var creds broker.Credentials
	if err := json.Unmarshal(plain, &creds); err != nil {
		return nil, fmt.Errorf("read credentials: %w", err)
	}
	return creds, nil
}

func (s *Service) LoginURL(ctx context.Context, req LoginURLRequest) (string, error) {
	a, b, err := s.owned(ctx, req.UserID, req.AccountID)
	if err != nil {
		return "", err
	}
	if !validRedirect(req.RedirectURL) {
		return "", response.New(response.CodeBadRequest, "redirect_url must be an https URL.")
	}
	creds, err := s.credentials(a)
	if err != nil {
		return "", err
	}
	return b.LoginURL(creds, req.RedirectURL, req.AccountID)
}

func validRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && u.Hostname() == "localhost")
}

func (s *Service) Connect(ctx context.Context, req ConnectRequest) (View, error) {
	a, b, err := s.owned(ctx, req.UserID, req.AccountID)
	if err != nil {
		return View{}, err
	}
	creds, err := s.credentials(a)
	if err != nil {
		return View{}, err
	}
	connectCtx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	sess, err := b.Connect(connectCtx, creds, req.Params)
	if err != nil {
		return View{}, err
	}
	s.forget(ctx, req.AccountID)
	s.store(ctx, a, sess)
	s.log.Info("broker session connected", "user_id", req.UserID, "account_id", req.AccountID, "broker", a.Broker)
	return s.view(ctx, a), nil
}

func (s *Service) owned(ctx context.Context, userID, accountID string) (Account, broker.Broker, error) {
	if err := checkUser(userID); err != nil {
		return Account{}, nil, err
	}
	id, err := parseID(accountID)
	if err != nil {
		return Account{}, nil, err
	}
	a, err := s.repo.Find(ctx, userID, id)
	if err != nil {
		return Account{}, nil, notFound(err)
	}
	b, err := s.Broker(a)
	return a, b, err
}

func (s *Service) view(ctx context.Context, a Account) View {
	v := a.View()
	n, err := s.redis.Exists(ctx, sessionKey(a.ID.Hex())).Result()
	v.LoggedIn = err == nil && n > 0
	return v
}

func (s *Service) cached(ctx context.Context, a Account) (broker.Session, bool) {
	raw, err := s.redis.Get(ctx, sessionKey(a.ID.Hex())).Bytes()
	if err != nil {
		return broker.Session{}, false
	}
	plain, err := s.vault.Open(raw, s.bind(a))
	if err != nil {
		return broker.Session{}, false
	}
	var sess broker.Session
	if json.Unmarshal(plain, &sess) != nil || time.Now().After(sess.ExpiresAt) {
		return broker.Session{}, false
	}
	return sess, true
}

func (s *Service) store(ctx context.Context, a Account, sess broker.Session) {
	ttl := time.Until(sess.ExpiresAt)
	if ttl <= 0 {
		return
	}
	plain, err := json.Marshal(sess)
	if err != nil {
		return
	}
	sealed, err := s.vault.Seal(plain, s.bind(a))
	if err != nil {
		return
	}
	s.redis.Set(ctx, sessionKey(a.ID.Hex()), sealed, ttl)
}

func (s *Service) bind(a Account) []byte {
	return []byte(a.ID.Hex() + "|" + a.UserID + "|" + a.Broker)
}

func checkUser(userID string) error {
	if !userIDPattern.MatchString(userID) {
		return response.New(response.CodeBadRequest, "user_id is missing or invalid.")
	}
	return nil
}

func parseID(raw string) (bson.ObjectID, error) {
	id, err := bson.ObjectIDFromHex(raw)
	if err != nil {
		return id, response.New(response.CodeBadRequest, "account_id is invalid.")
	}
	return id, nil
}

func notFound(err error) error {
	if errors.Is(err, errNotFound) {
		return response.New(response.CodeNotFound, "Broker account not found.")
	}
	return err
}

func sessionKey(id string) string { return database.AccountKey(database.KeySession, id) }

func cooldownKey(id string) string { return database.AccountKey(database.KeyLogin, id) }

func dailyKey(id string, now time.Time) string {
	return "th:logins:" + id + ":" + now.In(ist).Format("20060102")
}
