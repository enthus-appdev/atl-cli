package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// MentionResolver resolves a display name to a Jira accountId.
// Returns empty string if the user cannot be found.
type MentionResolver func(ctx context.Context, displayName string) (accountID string, err error)

// ResolveMentions walks an ADF document and resolves unresolved mention nodes.
// Unresolved mentions have an empty ID and a display name in Text (e.g. "@John Doe").
// After resolution, the mention's ID is set to the accountId.
// If the resolver returns empty string, the mention is converted to a plain text node.
func ResolveMentions(ctx context.Context, doc *ADF, resolver MentionResolver) error {
	if doc == nil {
		return nil
	}
	for i := range doc.Content {
		if err := resolveInContent(ctx, &doc.Content[i], resolver); err != nil {
			return err
		}
	}
	return nil
}

func resolveInContent(ctx context.Context, node *ADFContent, resolver MentionResolver) error {
	for i := range node.Content {
		child := &node.Content[i]

		if child.Type == "mention" && child.Attrs != nil && child.Attrs.ID == "" {
			displayName := strings.TrimPrefix(child.Attrs.Text, "@")

			accountID, err := resolver(ctx, displayName)
			if err != nil {
				return err
			}

			if accountID != "" {
				// RawAttrs, when set, wins over Attrs on marshal (see
				// ADFContent.RawAttrs), so a node carrying it must drop it
				// here or the resolved id would be silently discarded.
				child.Attrs.ID = accountID
				child.RawAttrs = nil
			} else {
				// Could not resolve - convert to plain text
				child.Type = "text"
				child.Text = child.Attrs.Text
				child.Attrs = nil
				child.RawAttrs = nil
			}
			continue
		}

		if err := resolveInContent(ctx, child, resolver); err != nil {
			return err
		}
	}
	return nil
}

// ErrMentionNotFound and ErrMentionAmbiguous classify a name mention that
// cannot be tied to exactly one account.
var (
	ErrMentionNotFound  = errors.New("no Jira user has this exact display name")
	ErrMentionAmbiguous = errors.New("several Jira users share this display name")
)

// selectMentionUser picks the account a @[Name] mention refers to among the
// search results. Only exact (case-insensitive) display-name matches count.
// Tiers, first non-empty wins: active staff ("atlassian") accounts, then any
// active account (Service Desk customers, apps), then any account. A tier with
// one entry resolves; a tier with several is ambiguous, because picking one
// would ping a person by guess.
func selectMentionUser(displayName string, users []*User) (*User, error) {
	var exact []*User
	for _, u := range users {
		if u != nil && u.AccountID != "" && strings.EqualFold(u.DisplayName, displayName) {
			exact = append(exact, u)
		}
	}

	tiers := []func(*User) bool{
		func(u *User) bool { return u.Active && u.AccountType == "atlassian" },
		func(u *User) bool { return u.Active },
		func(u *User) bool { return true },
	}
	for _, keep := range tiers {
		var tier []*User
		for _, u := range exact {
			if keep(u) {
				tier = append(tier, u)
			}
		}
		switch len(tier) {
		case 0:
			continue
		case 1:
			return tier[0], nil
		default:
			ids := make([]string, 0, len(tier))
			for _, u := range tier {
				ids = append(ids, fmt.Sprintf("%s (%s)", u.AccountID, u.AccountType))
			}
			return nil, fmt.Errorf("mention @[%s]: %w: %s; write @[id:<accountId>] for the intended one",
				displayName, ErrMentionAmbiguous, strings.Join(ids, ", "))
		}
	}
	return nil, fmt.Errorf("mention @[%s]: %w; check the spelling, write @[id:<accountId>], or put literal text in backticks",
		displayName, ErrMentionNotFound)
}

// AccountNameLookup returns the display name for an account id.
type AccountNameLookup func(ctx context.Context, accountID string) (string, error)

// FillMentionNames replaces the placeholder text of @[id:...] mentions (the
// "@<accountId>" the parser writes) with "@<display name>", which Jira shows
// where it does not render the mention live, such as notification emails. The
// account id stays authoritative: when the lookup fails or returns nothing,
// the mention is left as it was.
func FillMentionNames(ctx context.Context, doc *ADF, lookup AccountNameLookup) {
	if doc == nil || lookup == nil {
		return
	}
	names := map[string]string{}
	var walk func(nodes []ADFContent)
	walk = func(nodes []ADFContent) {
		for i := range nodes {
			n := &nodes[i]
			if n.Type == "mention" && n.Attrs != nil && n.Attrs.ID != "" && n.Attrs.Text == "@"+n.Attrs.ID {
				name, seen := names[n.Attrs.ID]
				if !seen {
					if got, err := lookup(ctx, n.Attrs.ID); err == nil {
						name = got
					}
					names[n.Attrs.ID] = name
				}
				if name != "" {
					n.Attrs.Text = "@" + name
					n.RawAttrs = nil
				}
			}
			walk(n.Content)
		}
	}
	walk(doc.Content)
}
