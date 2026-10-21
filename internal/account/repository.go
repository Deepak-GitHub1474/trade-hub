package account

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

var errNotFound = errors.New("account not found")

type Repository struct {
	col *mongo.Collection
}

func NewRepository(ctx context.Context, db *mongo.Database) (*Repository, error) {
	col := db.Collection("accounts")
	_, err := col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "user_id", Value: 1}, {Key: "broker", Value: 1}, {Key: "client_id", Value: 1}},
		Options: options.Index().SetUnique(true),
	})
	return &Repository{col: col}, err
}

func (r *Repository) Insert(ctx context.Context, a Account) error {
	_, err := r.col.InsertOne(ctx, a)
	return err
}

func (r *Repository) Find(ctx context.Context, userID string, id bson.ObjectID) (Account, error) {
	var a Account
	err := r.col.FindOne(ctx, bson.M{"_id": id, "user_id": userID}).Decode(&a)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return a, errNotFound
	}
	return a, err
}

func (r *Repository) First(ctx context.Context, userID string) (Account, error) {
	var a Account
	err := r.col.FindOne(ctx, bson.M{"user_id": userID}, options.FindOne().SetSort(bson.D{{Key: "created_at", Value: 1}})).Decode(&a)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return a, errNotFound
	}
	return a, err
}

func (r *Repository) List(ctx context.Context, userID string) ([]Account, error) {
	cur, err := r.col.Find(ctx, bson.M{"user_id": userID}, options.Find().SetSort(bson.D{{Key: "created_at", Value: 1}}))
	if err != nil {
		return nil, err
	}
	var out []Account
	return out, cur.All(ctx, &out)
}

func (r *Repository) Update(ctx context.Context, userID string, id bson.ObjectID, set bson.M) error {
	res, err := r.col.UpdateOne(ctx, bson.M{"_id": id, "user_id": userID}, bson.M{"$set": set})
	if err == nil && res.MatchedCount == 0 {
		return errNotFound
	}
	return err
}

func (r *Repository) Delete(ctx context.Context, userID string, id bson.ObjectID) error {
	res, err := r.col.DeleteOne(ctx, bson.M{"_id": id, "user_id": userID})
	if err == nil && res.DeletedCount == 0 {
		return errNotFound
	}
	return err
}
