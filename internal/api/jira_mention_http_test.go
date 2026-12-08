package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/enthus-appdev/atl-cli/internal/auth"
)

// fakeUserDirectory serves /user/search (paged by startAt/maxResults over
// users) and /user?accountId=, and records every request path.
type fakeUserDirectory struct {
	users    []*User
	requests []string
}

func (f *fakeUserDirectory) service(t *testing.T) *JiraService {
	t.Helper()
	client := &Client{
		cloudID: "test-cloud",
		tokens:  &auth.TokenSet{AccessToken: "test-token", ExpiresAt: time.Now().Add(time.Hour)},
		httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			f.requests = append(f.requests, r.URL.Path+"?"+r.URL.RawQuery)
			var body any
			switch {
			case strings.HasSuffix(r.URL.Path, "/user/search"):
				start, _ := strconv.Atoi(r.URL.Query().Get("startAt"))
				size, _ := strconv.Atoi(r.URL.Query().Get("maxResults"))
				page := []*User{}
				for i := start; i < len(f.users) && i < start+size; i++ {
					page = append(page, f.users[i])
				}
				body = page
			case strings.HasSuffix(r.URL.Path, "/user"):
				id := r.URL.Query().Get("accountId")
				for _, u := range f.users {
					if u.AccountID == id {
						body = u
					}
				}
				if body == nil {
					return &http.Response{StatusCode: http.StatusNotFound, Status: "404 Not Found", Body: io.NopCloser(strings.NewReader(`{}`)), Header: http.Header{}}, nil
				}
			default:
				t.Errorf("unexpected request %s", r.URL)
			}
			b, _ := json.Marshal(body)
			return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(string(b))), Header: http.Header{"Content-Type": {"application/json"}}}, nil
		})},
	}
	return NewJiraService(client)
}

func directoryWithFiller(n int, extra ...*User) []*User {
	users := make([]*User, 0, n+len(extra))
	for i := 0; i < n; i++ {
		users = append(users, testUser("fill-"+strconv.Itoa(i), "Filler "+strconv.Itoa(i), "customer", true))
	}
	return append(users, extra...)
}

func TestNewMentionResolver_ReadsPastFirstPage(t *testing.T) {
	dir := &fakeUserDirectory{users: directoryWithFiller(150,
		testUser("cust-1", "Jane Doe", "customer", true),
		testUser("staff-1", "Jane Doe", "atlassian", true),
	)}
	got, err := dir.service(t).NewMentionResolver()(context.Background(), "Jane Doe")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "staff-1" {
		t.Errorf("got %q, want staff-1", got)
	}
	if len(dir.requests) != 3 {
		t.Errorf("want 3 search pages (100, 52, empty), got %d: %v", len(dir.requests), dir.requests)
	}
}

func TestNewMentionResolver_CompleteSetJustBelowCapResolves(t *testing.T) {
	dir := &fakeUserDirectory{users: directoryWithFiller(mentionSearchMaxResults-51,
		testUser("staff-1", "Jane Doe", "atlassian", true),
	)}
	got, err := dir.service(t).NewMentionResolver()(context.Background(), "Jane Doe")
	if err != nil || got != "staff-1" {
		t.Fatalf("got %q, %v; want staff-1", got, err)
	}
}

func TestNewMentionResolver_ExactlyCapResolves(t *testing.T) {
	dir := &fakeUserDirectory{users: directoryWithFiller(mentionSearchMaxResults-1,
		testUser("staff-1", "Jane Doe", "atlassian", true),
	)}
	got, err := dir.service(t).NewMentionResolver()(context.Background(), "Jane Doe")
	if err != nil || got != "staff-1" {
		t.Fatalf("got %q, %v; want staff-1", got, err)
	}
}

func TestSearchUsersAll_DeduplicatesRepeatedAccounts(t *testing.T) {
	staff := testUser("staff-1", "Jane Doe", "atlassian", true)
	users := directoryWithFiller(99, staff)
	users = append(users, staff)
	dir := &fakeUserDirectory{users: users}
	got, err := dir.service(t).NewMentionResolver()(context.Background(), "Jane Doe")
	if err != nil || got != "staff-1" {
		t.Fatalf("got %q, %v; want staff-1", got, err)
	}
}

func TestSearchUsersAll_DuplicateOnlyPageAtCapIsComplete(t *testing.T) {
	users := directoryWithFiller(mentionSearchMaxResults-1,
		testUser("staff-1", "Jane Doe", "atlassian", true),
	)
	users = append(users, users[0])
	dir := &fakeUserDirectory{users: users}
	got, err := dir.service(t).NewMentionResolver()(context.Background(), "Jane Doe")
	if err != nil || got != "staff-1" {
		t.Fatalf("got %q, %v; want staff-1", got, err)
	}
}

func TestSearchUsersAll_KeepsLatestCopyOfRepeatedAccount(t *testing.T) {
	users := directoryWithFiller(99, testUser("staff-1", "Jane Doe", "atlassian", true))
	users = append(users, testUser("staff-1", "Jane Doe", "atlassian", false))
	dir := &fakeUserDirectory{users: users}
	got, err := dir.service(t).searchUsersAll(context.Background(), "Jane Doe")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if last := got[len(got)-1]; last.AccountID != "staff-1" || last.Active {
		t.Errorf("want the later, inactive copy of staff-1, got %+v", last)
	}
}

func TestNewMentionResolver_FailsClosedAtCap(t *testing.T) {
	dir := &fakeUserDirectory{users: directoryWithFiller(mentionSearchMaxResults+5,
		testUser("staff-1", "Jane Doe", "atlassian", true),
	)}
	_, err := dir.service(t).NewMentionResolver()(context.Background(), "Jane Doe")
	if !errors.Is(err, ErrMentionAmbiguous) {
		t.Fatalf("got %v, want ErrMentionAmbiguous", err)
	}
}

func TestNewMentionResolver_UnknownNameFails(t *testing.T) {
	dir := &fakeUserDirectory{users: directoryWithFiller(3)}
	_, err := dir.service(t).NewMentionResolver()(context.Background(), "Jane Doe")
	if !errors.Is(err, ErrMentionNotFound) {
		t.Fatalf("got %v, want ErrMentionNotFound", err)
	}
}

func TestTextToADFWithResolver_ResolvesNamesAndFillsIDs(t *testing.T) {
	dir := &fakeUserDirectory{users: []*User{
		testUser("staff-1", "Jane Doe", "atlassian", true),
		testUser("staff-2", "Max Muster", "atlassian", true),
	}}
	doc, err := TextToADFWithResolver(context.Background(),
		"Hi @[jane doe], @[id:staff-2] and @[id:staff-2] again, @[id:gone-9]", dir.service(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []string
	for _, n := range doc.Content[0].Content {
		if n.Type == "mention" {
			got = append(got, n.Attrs.ID+"="+n.Attrs.Text)
		}
	}
	want := "staff-1=@jane doe,staff-2=@Max Muster,staff-2=@Max Muster,gone-9=@gone-9"
	if strings.Join(got, ",") != want {
		t.Errorf("got %v, want %s", got, want)
	}
	lookups := 0
	for _, r := range dir.requests {
		if strings.Contains(r, "/user?") {
			lookups++
		}
	}
	if lookups != 2 {
		t.Errorf("want one lookup per distinct id (2), got %d: %v", lookups, dir.requests)
	}
}

func TestTextToADFWithResolver_UnknownNameAborts(t *testing.T) {
	dir := &fakeUserDirectory{}
	if _, err := TextToADFWithResolver(context.Background(), "Hi @[Nobody Here]", dir.service(t)); !errors.Is(err, ErrMentionNotFound) {
		t.Fatalf("got %v, want ErrMentionNotFound", err)
	}
}
