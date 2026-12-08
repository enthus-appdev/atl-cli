package api

import (
	"context"
	"encoding/json"
	"testing"
)

func TestTextToADFWithResolver_IDMentionSkipsResolver(t *testing.T) {
	doc := MarkdownToADF("cc @[id:direct-123]")

	resolverCalled := false
	resolver := func(ctx context.Context, displayName string) (string, error) {
		resolverCalled = true
		return "", nil
	}

	err := ResolveMentions(context.Background(), doc, resolver)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if resolverCalled {
		t.Error("resolver should not be called for @[id:...] mentions")
	}

	mention := doc.Content[0].Content[1]
	if mention.Type != "mention" {
		t.Errorf("expected mention node, got %q", mention.Type)
	}
	if mention.Attrs.ID != "direct-123" {
		t.Errorf("expected ID 'direct-123', got %q", mention.Attrs.ID)
	}
}

func TestTextToADFWithResolver_MentionRoundTrip(t *testing.T) {
	// Parse → resolve → serialize to JSON → verify mention node structure
	doc := MarkdownToADF("Hello @[id:acc-999]")

	err := ResolveMentions(context.Background(), doc, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("failed to marshal ADF: %v", err)
	}

	jsonStr := string(data)

	// Verify the JSON contains the expected mention structure
	var parsed ADF
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}

	mention := parsed.Content[0].Content[1]
	if mention.Type != "mention" {
		t.Errorf("expected mention type in JSON, got %q (json: %s)", mention.Type, jsonStr)
	}
	if mention.Attrs == nil {
		t.Fatal("expected attrs in mention node")
	}
	if mention.Attrs.ID != "acc-999" {
		t.Errorf("expected id 'acc-999', got %q", mention.Attrs.ID)
	}
}
