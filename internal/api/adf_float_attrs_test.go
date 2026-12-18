package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// A description with a mediaSingle sized as a fraction of the column and a
// resized table, the two places Jira stores non-integer numbers in attrs.
const fractionalAttrsDoc = `{"type":"doc","version":1,"content":[
{"type":"mediaSingle","attrs":{"layout":"align-start","width":33.33333333333333,"widthType":"percentage"},"content":[
 {"type":"media","attrs":{"type":"file","id":"e62e8833","collection":"","alt":"mockup.png","width":315,"height":225}}]},
{"type":"table","content":[{"type":"tableRow","content":[
 {"type":"tableCell","attrs":{"colwidth":[190.5]},"content":[{"type":"paragraph","content":[{"type":"text","text":"cell"}]}]}]}]}]}`

func TestADF_UnmarshalsFractionalAttrs(t *testing.T) {
	var doc ADF
	if err := json.Unmarshal([]byte(fractionalAttrsDoc), &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := doc.Content[0].Attrs.Width; got != 33.33333333333333 {
		t.Errorf("mediaSingle width = %v, want 33.33333333333333", got)
	}
	if got := doc.Content[1].Content[0].Content[0].Attrs.Colwidth; len(got) != 1 || got[0] != 190.5 {
		t.Errorf("colwidth = %v, want [190.5]", got)
	}
}

func TestConvertAttrs_KeepsFractionalWidths(t *testing.T) {
	result := convertAttrs(&ADFAttrs{Width: 33.5, Height: 225, Colwidth: []float64{190.5, 100}})
	if result["width"] != 33.5 {
		t.Errorf("width = %v, want 33.5", result["width"])
	}
	if result["height"] != float64(225) {
		t.Errorf("height = %v, want 225", result["height"])
	}
	cw, ok := result["colwidth"].([]float64)
	if !ok || len(cw) != 2 || cw[0] != 190.5 {
		t.Errorf("colwidth = %#v, want []float64{190.5, 100}", result["colwidth"])
	}
}

func TestADFToText_RendersDocWithFractionalAttrs(t *testing.T) {
	var doc ADF
	if err := json.Unmarshal([]byte(fractionalAttrsDoc), &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := ADFToText(&doc); !strings.Contains(got, "cell") {
		t.Errorf("rendered text lost the table cell: %q", got)
	}
}
