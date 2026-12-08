package api

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func u(id, name, accountType string, active bool) *User {
	return &User{AccountID: id, DisplayName: name, AccountType: accountType, Active: active}
}

func TestSelectMentionUser_SingleStaffAccount(t *testing.T) {
	got, err := selectMentionUser("Jane Doe", []*User{
		u("staff-1", "Jane Doe", "atlassian", true),
		u("cust-9", "Frau Jane Doe (jane@example.com)", "customer", true),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.AccountID != "staff-1" {
		t.Errorf("got %q, want staff-1", got.AccountID)
	}
}

func TestSelectMentionUser_CaseInsensitive(t *testing.T) {
	got, err := selectMentionUser("jane doe", []*User{u("staff-1", "Jane Doe", "atlassian", true)})
	if err != nil || got.AccountID != "staff-1" {
		t.Fatalf("got %v, %v; want staff-1", got, err)
	}
}

// A customer account with the identical display name must never win over the
// staff account, whichever order the search returns them in.
func TestSelectMentionUser_StaffBeatsCustomerTwin(t *testing.T) {
	for _, users := range [][]*User{
		{u("cust-1", "Jane Doe", "customer", true), u("staff-1", "Jane Doe", "atlassian", true)},
		{u("staff-1", "Jane Doe", "atlassian", true), u("cust-1", "Jane Doe", "customer", true)},
	} {
		got, err := selectMentionUser("Jane Doe", users)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.AccountID != "staff-1" {
			t.Errorf("got %q, want staff-1", got.AccountID)
		}
	}
}

func TestSelectMentionUser_ActiveStaffBeatsDeactivatedStaff(t *testing.T) {
	got, err := selectMentionUser("Jane Doe", []*User{
		u("old-1", "Jane Doe", "atlassian", false),
		u("staff-1", "Jane Doe", "atlassian", true),
	})
	if err != nil || got.AccountID != "staff-1" {
		t.Fatalf("got %v, %v; want staff-1", got, err)
	}
}

// Service Desk replies mention customers; a lone customer match still resolves.
func TestSelectMentionUser_LoneCustomerResolves(t *testing.T) {
	got, err := selectMentionUser("Herr Max Muster (max@example.com)", []*User{
		u("cust-1", "Herr Max Muster (max@example.com)", "customer", true),
	})
	if err != nil || got.AccountID != "cust-1" {
		t.Fatalf("got %v, %v; want cust-1", got, err)
	}
}

// A former colleague still resolves when no active account carries the name,
// as it did before the stricter selection.
func TestSelectMentionUser_LoneDeactivatedResolves(t *testing.T) {
	got, err := selectMentionUser("Jane Doe", []*User{u("old-1", "Jane Doe", "atlassian", false)})
	if err != nil || got.AccountID != "old-1" {
		t.Fatalf("got %v, %v; want old-1", got, err)
	}
}

func TestSelectMentionUser_AmbiguousStaffFails(t *testing.T) {
	_, err := selectMentionUser("Jane Doe", []*User{
		u("staff-1", "Jane Doe", "atlassian", true),
		u("staff-2", "Jane Doe", "atlassian", true),
	})
	if !errors.Is(err, ErrMentionAmbiguous) {
		t.Fatalf("got %v, want ErrMentionAmbiguous", err)
	}
	for _, want := range []string{"staff-1", "staff-2", "@[id:"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

func TestSelectMentionUser_AmbiguousCustomersFail(t *testing.T) {
	_, err := selectMentionUser("Jane Doe", []*User{
		u("cust-1", "Jane Doe", "customer", true),
		u("cust-2", "Jane Doe", "customer", true),
	})
	if !errors.Is(err, ErrMentionAmbiguous) {
		t.Fatalf("got %v, want ErrMentionAmbiguous", err)
	}
}

func TestSelectMentionUser_NoExactMatchFails(t *testing.T) {
	for _, users := range [][]*User{
		nil,
		{u("staff-1", "Jane Doering", "atlassian", true)},
		{u("cust-1", "Frau Jane Doe (jane@example.com)", "customer", true)},
	} {
		_, err := selectMentionUser("Jane Doe", users)
		if !errors.Is(err, ErrMentionNotFound) {
			t.Fatalf("users %v: got %v, want ErrMentionNotFound", users, err)
		}
		if !strings.Contains(err.Error(), "@[Jane Doe]") {
			t.Errorf("error %q does not quote the mention", err)
		}
	}
}

func TestFillMentionNames_FillsIDMentionText(t *testing.T) {
	doc := MarkdownToADF("Hi @[id:acc-1], see\n\n- item for @[id:acc-2]")
	lookup := func(_ context.Context, id string) (string, error) {
		return map[string]string{"acc-1": "Jane Doe", "acc-2": "Max Muster"}[id], nil
	}
	FillMentionNames(context.Background(), doc, lookup)

	var texts []string
	var walk func(n []ADFContent)
	walk = func(n []ADFContent) {
		for _, c := range n {
			if c.Type == "mention" {
				texts = append(texts, c.Attrs.ID+"="+c.Attrs.Text)
			}
			walk(c.Content)
		}
	}
	walk(doc.Content)
	got := strings.Join(texts, ",")
	if got != "acc-1=@Jane Doe,acc-2=@Max Muster" {
		t.Errorf("got %q", got)
	}
}

// The id is authoritative: a failed or empty lookup keeps the mention as it was.
func TestFillMentionNames_LookupFailureKeepsMention(t *testing.T) {
	doc := MarkdownToADF("Hi @[id:acc-1] and @[id:acc-2]")
	lookup := func(_ context.Context, id string) (string, error) {
		if id == "acc-1" {
			return "", errors.New("boom")
		}
		return "", nil
	}
	FillMentionNames(context.Background(), doc, lookup)

	para := doc.Content[0].Content
	if para[1].Type != "mention" || para[1].Attrs.ID != "acc-1" || para[1].Attrs.Text != "@acc-1" {
		t.Errorf("acc-1 mention changed: %+v", para[1].Attrs)
	}
	if para[3].Type != "mention" || para[3].Attrs.ID != "acc-2" || para[3].Attrs.Text != "@acc-2" {
		t.Errorf("acc-2 mention changed: %+v", para[3].Attrs)
	}
}

// A name mention keeps the text the author wrote; only bare-id text is replaced.
func TestFillMentionNames_LeavesNameMentionsAlone(t *testing.T) {
	doc := MarkdownToADF("Hi @[Jane Doe]")
	doc.Content[0].Content[1].Attrs.ID = "acc-1"
	called := false
	FillMentionNames(context.Background(), doc, func(context.Context, string) (string, error) {
		called = true
		return "Someone Else", nil
	})
	if called {
		t.Error("lookup called for a name mention")
	}
	if got := doc.Content[0].Content[1].Attrs.Text; got != "@Jane Doe" {
		t.Errorf("got %q", got)
	}
}

// Literal @[...] text in code is never a mention, so it can never fail resolution.
func TestResolveMentions_CodeIsNotAMention(t *testing.T) {
	doc := MarkdownToADF("Use `@[Not A Person]` inline.\n\n```\n@[Not A Person] in a fence\n```")
	err := ResolveMentions(context.Background(), doc, func(_ context.Context, name string) (string, error) {
		t.Errorf("resolver called for %q", name)
		return "", nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var walk func(n []ADFContent)
	walk = func(n []ADFContent) {
		for _, c := range n {
			if c.Type == "mention" {
				t.Errorf("unexpected mention node %+v", c.Attrs)
			}
			walk(c.Content)
		}
	}
	walk(doc.Content)
}
