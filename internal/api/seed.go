package api

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"golang.org/x/crypto/bcrypt"
)

// Seed creates demo accounts without resetting passwords or overwriting stories.
func (a *Server) Seed(ctx context.Context, pwA, pwB string) error {
	if pwA == pwB || len(pwA) < 12 || len(pwB) < 12 || len(pwA) > 72 || len(pwB) > 72 {
		return errors.New("invalid demo passwords")
	}
	for email, pw := range map[string]string{"demo-a@pixelday.app": pwA, "demo-b@pixelday.app": pwB} {
		hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		var u user
		err = a.users.FindOneAndUpdate(ctx, bson.M{"email": email}, bson.M{"$setOnInsert": bson.M{"password_hash": hash}}, options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&u)
		if err != nil {
			return err
		}
		if bcrypt.CompareHashAndPassword(u.Password, []byte(pw)) != nil {
			return errors.New("existing account")
		}
		if email != "demo-a@pixelday.app" {
			continue
		}
		for _, item := range []struct {
			date, mood, title, body, activity string
			energy                            int
		}{
			{"2026-11-01", "happy", "Hari libur", "Bermain di taman.", "Bermain", 4},
			{"2026-11-02", "normal", "Kelas pagi", "Mencatat materi.", "Kuliah", 3},
			{"2026-11-03", "tired", "Selesai latihan", "Pulang lebih awal.", "Berlari", 2},
			{"2026-12-01", "happy", "Pagi cerah", "Menyusuri taman.", "Bersepeda", 4},
			{"2026-12-02", "normal", "Hari biasa", "Menamatkan satu bab.", "Membaca", 3},
			{"2026-12-03", "tired", "Hari panjang", "Istirahat lebih awal.", "Beres-beres", 1},
			{"2026-12-05", "happy", "Bertemu teman", "Sempat mengobrol.", "Jalan kaki", 4},
			{"2026-12-06", "sad", "Hujan", "Rindu rumah.", "Menulis", 2},
		} {
			now := time.Now().UTC()
			filter := bson.M{"user_id": u.ID, "entry_date": item.date}
			doc := bson.M{"mood": item.mood, "title": item.title, "body": item.body, "activity": item.activity, "energy": item.energy, "created_at": now, "updated_at": now}
			if _, err := a.entries.UpdateOne(ctx, filter, bson.M{"$setOnInsert": doc}, options.UpdateOne().SetUpsert(true)); err != nil {
				return err
			}
		}
	}
	return nil
}
