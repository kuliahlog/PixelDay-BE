package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestJournalInput(t *testing.T) {
	if _, ok := journalFields([]byte(`{"title":"\ufeff "}`), true); ok {
		t.Error("accepted Dart-blank title")
	}
	for _, bad := range []string{`{}`, `null`, `{"user_id":"x"}`, `{"title":null}`, `{"title":"  "}`, `{"body":false}`, `{"title":"a\nb"}`, `{"energy":2.5}`, `{"energy":0}`, `{"mood":"blue"}`, `{"entry_date":"2026-02-29"}`, `{"entry_date":"0000-01-01"}`, `{"activity":"` + strings.Repeat("a", 101) + `"}`} {
		if _, ok := journalFields([]byte(bad), true); ok {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, ok := journalFields([]byte(`{"energy":3}`), false); ok {
		t.Fatal("partial create")
	}
	title := strings.Repeat("👨‍👩‍👧", 80)
	fields, ok := journalFields([]byte(`{"title":" `+title+` ","entry_date":"2024-02-29"}`), true)
	if !ok || fields["title"] != title {
		t.Fatal("valid grapheme or leap day rejected")
	}
}

func TestHTTPWithMongo(t *testing.T) {
	uri := os.Getenv("TEST_MONGODB_URI")
	if uri == "" {
		t.Skip("set TEST_MONGODB_URI for isolated MongoDB tests")
	}
	client, err := mongo.Connect(options.Client().ApplyURI(uri).SetTimeout(5 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	defer client.Disconnect(ctx)
	db := client.Database("pixelday_test_" + bson.NewObjectID().Hex())
	defer db.Drop(ctx)
	api := New(db)
	passA, passB := rand.Text(), rand.Text()
	for range 2 {
		if err := api.EnsureIndexes(ctx); err != nil {
			t.Fatal(err)
		}
		if err := api.Seed(ctx, passA, passB); err != nil {
			t.Fatal(err)
		}
	}
	handler := api.Handler()
	call := func(method, path, token, body string, want int, tag ...string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if len(tag) > 0 {
			req.Header.Set("If-Match", tag[0])
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d", method, path, w.Code, want)
		}
		if want == 204 {
			return nil
		}
		var data any
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		if want >= 400 {
			code := map[int]string{400: "invalid_input", 401: "unauthorized", 404: "not_found", 409: "date_conflict", 412: "entry_changed"}[want]
			if path == "auth/register" && want == 409 {
				code = "email_taken"
			}
			if data.(map[string]any)["code"] != code {
				t.Fatal("wrong error code")
			}
		}
		if rows, ok := data.([]any); ok {
			return map[string]any{"rows": rows}
		}
		return data.(map[string]any)
	}
	login := func(account, pw string, status int) map[string]any {
		return call("POST", "auth/login", "", `{"email":"demo-`+account+`@pixelday.app","password":"`+pw+`"}`, status)
	}
	login("a", passA+" ", 401)
	a := login("a", passA, 200)
	sessionB := login("b", passB, 200)
	b := sessionB["access_token"].(string)
	old := a["access_token"].(string)
	const entries = "journal-entries"
	const year = entries + "?year=2026"
	// Public registration creates an isolated session and never replaces credentials.
	{
		const path = "auth/register"
		for _, body := range []string{
			`{"email":"invalid","password":"` + passA + `"}`,
			`{"email":"new@example.org","password":"1234567"}`,
			`{"email":"new@example.org","password":"        "}`,
			`{"email":"new@example.org","password":"` + strings.Repeat("😀", 19) + `"}`,
			`{"email":"new@example.org","password":"` + passA + `","user_id":"other"}`,
		} {
			call("POST", path, "", body, 400)
		}
		credentials := `{"email":" New@Example.org ","password":" ` + rand.Text() + ` "}`
		created := call("POST", path, "", credentials, 201)
		if created["email"] != "new@example.org" || created["refresh_token"] == nil || created["password_hash"] != nil {
			t.Fatal("invalid registration session")
		}
		if len(call("GET", year, created["access_token"].(string), "", 200)["rows"].([]any)) != 0 {
			t.Fatal("new journal must be empty")
		}
		duplicate := `{"email":"new@example.org","password":"` + passB + `"}`
		call("POST", path, "", duplicate, 409)
		call("POST", "auth/login", "", duplicate, 401)
		if call("POST", "auth/login", "", credentials, 200)["user_id"] != created["user_id"] {
			t.Fatal("original account changed")
		}
	}
	call("GET", year, "", "", 401)
	call("GET", entries+"?year=0", old, "", 400)
	rows := call("GET", year, old, "", 200)["rows"].([]any)
	if len(rows) != 8 || rows[0].(map[string]any)["entry_date"] != "2026-11-01" {
		t.Fatal("bad seed or sort")
	}
	if len(call("GET", year, b, "", 200)["rows"].([]any)) != 0 {
		t.Fatal("account leak")
	}
	refresh := `{"refresh_token":"` + a["refresh_token"].(string) + `"}`
	next := call("POST", "auth/refresh", "", refresh, 200)
	if next["user_id"] != a["user_id"] || next["email"] != "demo-a@pixelday.app" || next["refresh_token"] == a["refresh_token"] {
		t.Fatal("rotation")
	}
	token := next["access_token"].(string)
	call("POST", "auth/refresh", "", refresh, 401)
	call("GET", year, old, "", 401)
	const draft = `{"entry_date":"2026-12-04","mood":"angry","title":" Uji ","body":"Fiktif","activity":"Jalan","energy":3}`
	call("POST", entries, token, `{"user_id":"a"}`, 400)
	obj := call("POST", entries, token, draft, 201)
	if obj["user_id"] != nil || obj["title"] != "Uji" || obj["created_at"] == nil {
		t.Fatal("wrong representation")
	}
	call("POST", entries, token, draft, 409)
	call("POST", entries, b, draft, 201)
	id := obj["id"].(string)
	path := entries + "/" + id
	call("PATCH", path, b, `{"mood":"sad"}`, 404)
	call("DELETE", path, b, "", 404)
	call("PATCH", path, token, `{"entry_date":"2026-12-03"}`, 409)
	tag := `"` + obj["updated_at"].(string) + `"`
	updated := call("PATCH", path, token, `{"entry_date":"2024-02-29"}`, 200, tag)
	call("PATCH", path, token, `{"body":"stale"}`, 412, tag)
	call("PATCH", path, b, `{"body":"stale"}`, 404, tag)
	if updated["id"] != id || updated["mood"] != "angry" || updated["created_at"] != obj["created_at"] {
		t.Fatal("partial update")
	}
	if len(call("GET", entries+"?year=2024", token, "", 200)["rows"].([]any)) != 1 {
		t.Fatal("year move")
	}
	if call("DELETE", path, token, "", 200)["id"] != id {
		t.Fatal("deleted wrong ID")
	}
	call("DELETE", path, token, "", 404)
	call("POST", "auth/logout", token, "", 204)
	call("GET", year, token, "", 401)
	call("POST", "auth/refresh", "", `{"refresh_token":"`+next["refresh_token"].(string)+`"}`, 401)
	if _, err := db.Collection("sessions").UpdateMany(ctx, bson.M{}, bson.M{"$set": bson.M{"expires_at": time.Now().Add(-time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	call("GET", year, b, "", 401)
	call("POST", "auth/logout", b, `{"refresh_token":"`+sessionB["refresh_token"].(string)+`"}`, 204)
	call("POST", "auth/refresh", "", `{"refresh_token":"`+sessionB["refresh_token"].(string)+`"}`, 401)
}
