package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"golang.org/x/crypto/bcrypt"
)

type user struct {
	ID       bson.ObjectID `bson:"_id"`
	Email    string        `bson:"email"`
	Password []byte        `bson:"password_hash"`
}

type session struct {
	UserID  bson.ObjectID `bson:"user_id" json:"user_id"`
	Email   string        `bson:"email" json:"email"`
	Access  string        `bson:"-" json:"access_token"`
	Refresh string        `bson:"-" json:"refresh_token"`
	Expires time.Time     `bson:"expires_at" json:"expires_at"`
}

func digest(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func (s *session) rotate() bson.M {
	s.Access, s.Refresh = rand.Text(), rand.Text()
	now := time.Now().UTC().Truncate(time.Millisecond)
	s.Expires = now.Add(15 * time.Minute)
	return bson.M{"access_hash": digest(s.Access), "refresh_hash": digest(s.Refresh), "expires_at": s.Expires, "refresh_until": now.Add(30 * 24 * time.Hour)}
}

func (a *api) login(w http.ResponseWriter, r *http.Request) {
	var input map[string]string
	if json.Unmarshal(readBody(w, r), &input) != nil || len(input) != 2 || strings.TrimSpace(input["email"]) == "" || input["password"] == "" {
		fail(w, 400)
		return
	}
	var u user
	err := a.users.FindOne(r.Context(), bson.M{"email": strings.ToLower(strings.TrimSpace(input["email"]))}).Decode(&u)
	if err != nil {
		dbFailure(w, err, 401)
		return
	}
	pw := []byte(input["password"])
	if len(pw) > 72 || bcrypt.CompareHashAndPassword(u.Password, pw) != nil {
		fail(w, 401)
		return
	}
	s := session{UserID: u.ID, Email: u.Email}
	doc := s.rotate()
	doc["user_id"], doc["email"] = u.ID, u.Email
	if _, err := a.sessions.InsertOne(r.Context(), doc); err != nil {
		fail(w, 503)
		return
	}
	reply(w, 200, s)
}

func (a *api) refresh(w http.ResponseWriter, r *http.Request) {
	var input map[string]string
	if json.Unmarshal(readBody(w, r), &input) != nil || len(input) != 1 || input["refresh_token"] == "" {
		fail(w, 400)
		return
	}
	filter := bson.M{"refresh_hash": digest(input["refresh_token"]), "refresh_until": bson.M{"$gt": time.Now()}}
	// The old token can win only once, even for concurrent requests.
	var s session
	update := bson.M{"$set": s.rotate()}
	err := a.sessions.FindOneAndUpdate(r.Context(), filter, update, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&s)
	if err != nil {
		dbFailure(w, err, 401)
		return
	}
	reply(w, 200, s)
}

func accessFilter(r *http.Request) bson.M {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		token = ""
	}
	return bson.M{"access_hash": digest(token), "expires_at": bson.M{"$gt": time.Now()}}
}

func (a *api) logout(w http.ResponseWriter, r *http.Request) {
	filter := accessFilter(r)
	// A matching refresh credential can revoke even after access expires.
	if r.ContentLength != 0 {
		var input map[string]string
		if json.Unmarshal(readBody(w, r), &input) != nil || len(input) != 1 || input["refresh_token"] == "" {
			fail(w, 400)
			return
		}
		delete(filter, "expires_at")
		filter["refresh_hash"] = digest(input["refresh_token"])
	}
	err := a.sessions.FindOneAndDelete(r.Context(), filter).Err()
	if err != nil {
		dbFailure(w, err, 401)
		return
	}
	w.WriteHeader(204)
}
