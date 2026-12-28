package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/clipperhouse/uax29/v2/graphemes"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type entry struct {
	ID       bson.ObjectID `bson:"_id" json:"id"`
	Date     string        `bson:"entry_date" json:"entry_date"`
	Mood     string        `bson:"mood" json:"mood"`
	Title    string        `bson:"title" json:"title"`
	Body     string        `bson:"body" json:"body"`
	Activity string        `bson:"activity" json:"activity"`
	Energy   int           `bson:"energy" json:"energy"`
	Created  time.Time     `bson:"created_at" json:"created_at"`
	Updated  time.Time     `bson:"updated_at" json:"updated_at"`
}

func journalFields(raw []byte, partial bool) (bson.M, bool) {
	var fields bson.M
	if json.Unmarshal(raw, &fields) != nil || len(fields) == 0 || (!partial && len(fields) != 6) {
		return nil, false
	}
	for key, value := range fields {
		text, _ := value.(string)
		switch key {
		case "entry_date":
			date, err := time.Parse(time.DateOnly, text)
			if err != nil || date.Year() < 1 {
				return nil, false
			}
		case "mood":
			switch text {
			case "happy", "normal", "sad", "angry", "tired":
			default:
				return nil, false
			}
		case "energy":
			n, ok := value.(float64)
			if !ok || n < 1 || n > 5 || n != float64(int(n)) {
				return nil, false
			}
			fields[key] = int(n)
		case "title", "body", "activity":
			text = strings.TrimFunc(text, func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' })
			if text == "" || key == "title" && strings.ContainsAny(text, "\r\n") {
				return nil, false
			}
			left := map[string]int{"title": 80, "body": 2000, "activity": 100}[key]
			for it := graphemes.FromString(text); it.Next(); {
				left--
				if left < 0 {
					return nil, false
				}
			}
			fields[key] = text
		default:
			return nil, false
		}
	}
	return fields, true
}

func (a *Server) journal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var s session
	if err := a.sessions.FindOne(ctx, accessFilter(r)).Decode(&s); err != nil {
		dbFailure(w, err, 401)
		return
	}
	filter := bson.M{"user_id": s.UserID}
	if r.Method == "GET" || r.Method == "HEAD" {
		year, err := strconv.Atoi(r.URL.Query().Get("year"))
		if err != nil || year < 1 || year > 9999 {
			fail(w, 400)
			return
		}
		// A prefix upper bound also works for December 9999.
		filter["entry_date"] = bson.M{"$gte": fmt.Sprintf("%04d-01-01", year), "$lt": fmt.Sprintf("%04d-13", year)}
		cursor, err := a.entries.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "entry_date", Value: 1}}).SetLimit(366))
		if err != nil {
			fail(w, 503)
			return
		}
		rows := []entry{}
		if err := cursor.All(ctx, &rows); err != nil {
			fail(w, 503)
			return
		}
		reply(w, 200, rows)
		return
	}
	if r.Method != "POST" {
		id, err := bson.ObjectIDFromHex(r.PathValue("id"))
		if err != nil {
			fail(w, 400)
			return
		}
		filter["_id"] = id
		if r.Method == "DELETE" {
			if err := a.entries.FindOneAndDelete(ctx, filter).Err(); err != nil {
				dbFailure(w, err, 404)
				return
			}
			reply(w, 200, bson.M{"id": id})
			return
		}
	}
	fields, ok := journalFields(readBody(w, r), r.Method == "PATCH")
	if !ok {
		fail(w, 400)
		return
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	fields["updated_at"] = now
	if r.Method == "POST" {
		id := bson.NewObjectID()
		fields["_id"], fields["user_id"], fields["created_at"] = id, s.UserID, now
		if _, err := a.entries.InsertOne(ctx, fields); err != nil {
			dbFailure(w, err, 404)
			return
		}
		delete(fields, "_id")
		delete(fields, "user_id")
		fields["id"] = id
		reply(w, 201, fields)
		return
	}
	// Flutter sends the version the editor opened, not the latest cached version.
	tag := r.Header.Get("If-Match")
	if tag != "" {
		value, err := strconv.Unquote(tag)
		version, parseErr := time.Parse(time.RFC3339Nano, value)
		if err != nil || parseErr != nil {
			fail(w, 400)
			return
		}
		filter["updated_at"] = version
		if !now.After(version) {
			fields["updated_at"] = version.Add(time.Millisecond)
		}
	}
	var updated entry
	err := a.entries.FindOneAndUpdate(ctx, filter, bson.M{"$set": fields}, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&updated)
	if tag != "" && errors.Is(err, mongo.ErrNoDocuments) {
		delete(filter, "updated_at")
		err = a.entries.FindOne(ctx, filter).Err()
		if err == nil {
			fail(w, 412)
			return
		}
	}
	if err != nil {
		dbFailure(w, err, 404)
		return
	}
	reply(w, 200, updated)
}
