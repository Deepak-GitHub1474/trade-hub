package order

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"trade-hub/internal/broker"
)

var errNotFound = errors.New("order not found")

var liveStatuses = []broker.Status{Pending, Unknown, broker.Open, broker.TriggerPending}

type Repository struct {
	col *mongo.Collection
}

func NewRepository(ctx context.Context, db *mongo.Database) (*Repository, error) {
	col := db.Collection("orders")
	_, err := col.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "account_id", Value: 1}, {Key: "client_order_id", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "account_id", Value: 1}, {Key: "order_id", Value: 1}}},
		{Keys: bson.D{{Key: "account_id", Value: 1}, {Key: "order_tag", Value: 1}}},
		{Keys: bson.D{{Key: "user_id", Value: 1}, {Key: "created_at", Value: -1}}},
		{Keys: bson.D{{Key: "status", Value: 1}, {Key: "updated_at", Value: 1}}},
	})
	return &Repository{col: col}, err
}

func (r *Repository) Insert(ctx context.Context, rec Record) error {
	_, err := r.col.InsertOne(ctx, rec)
	return err
}

func (r *Repository) ByClientOrderID(ctx context.Context, accountID, clientOrderID string) (Record, error) {
	var rec Record
	err := r.col.FindOne(ctx, bson.M{"account_id": accountID, "client_order_id": clientOrderID}).Decode(&rec)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return rec, errNotFound
	}
	return rec, err
}

func (r *Repository) Set(ctx context.Context, id bson.ObjectID, fields bson.M) error {
	fields["updated_at"] = time.Now().UTC()
	_, err := r.col.UpdateByID(ctx, id, bson.M{"$set": fields})
	return err
}

func (r *Repository) Apply(ctx context.Context, accountID string, st broker.OrderStatus) (bool, error) {
	match := bson.A{bson.M{"order_id": st.OrderID}}
	if st.OrderTag != "" {
		match = append(match, bson.M{"order_tag": st.OrderTag})
	}
	state := bson.M{
		"order_id": st.OrderID, "status": st.Status, "type": st.Type, "quantity": st.Quantity, "price": st.Price,
		"trigger_price": st.TriggerPrice, "filled_quantity": st.FilledQuantity, "average_price": st.AveragePrice,
	}
	filter := bson.M{"account_id": accountID, "$or": match, "$nor": bson.A{state}}
	set := bson.M{"message": st.Message, "updated_at": time.Now().UTC()}
	for k, v := range state {
		set[k] = v
	}
	res, err := r.col.UpdateOne(ctx, filter, bson.M{"$set": set})
	if err != nil {
		return false, err
	}
	return res.ModifiedCount > 0, nil
}

func (r *Repository) Live(ctx context.Context, since time.Time) ([]Record, error) {
	cur, err := r.col.Find(ctx, bson.M{"status": bson.M{"$in": liveStatuses}, "updated_at": bson.M{"$gte": since}})
	if err != nil {
		return nil, err
	}
	var out []Record
	return out, cur.All(ctx, &out)
}

func (r *Repository) DeleteAccount(ctx context.Context, accountID string) (int64, error) {
	res, err := r.col.DeleteMany(ctx, bson.M{"account_id": accountID})
	if err != nil {
		return 0, err
	}
	return res.DeletedCount, nil
}

func (r *Repository) History(ctx context.Context, userID, accountID string, before time.Time, limit int) ([]Record, error) {
	filter := bson.M{"user_id": userID, "created_at": bson.M{"$lt": before}}
	if accountID != "" {
		filter["account_id"] = accountID
	}
	cur, err := r.col.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, err
	}
	out := []Record{}
	return out, cur.All(ctx, &out)
}
