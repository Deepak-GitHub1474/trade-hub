package basket

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

var errNotFound = errors.New("basket not found")

type Repository struct {
	col *mongo.Collection
}

func NewRepository(ctx context.Context, db *mongo.Database) (*Repository, error) {
	col := db.Collection("baskets")
	_, err := col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "user_id", Value: 1}, {Key: "updated_at", Value: -1}},
	})
	return &Repository{col: col}, err
}

func (r *Repository) List(ctx context.Context, userID string) ([]Basket, error) {
	cur, err := r.col.Find(ctx, bson.M{"user_id": userID},
		options.Find().SetSort(bson.D{{Key: "updated_at", Value: -1}}).SetLimit(maxBaskets))
	if err != nil {
		return nil, err
	}
	out := []Basket{}
	return out, cur.All(ctx, &out)
}

func (r *Repository) Count(ctx context.Context, userID string) (int64, error) {
	return r.col.CountDocuments(ctx, bson.M{"user_id": userID})
}

func (r *Repository) Insert(ctx context.Context, b Basket) error {
	_, err := r.col.InsertOne(ctx, b)
	return err
}

func (r *Repository) Replace(ctx context.Context, b Basket) error {
	res, err := r.col.ReplaceOne(ctx, bson.M{"_id": b.ID, "user_id": b.UserID}, b)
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
