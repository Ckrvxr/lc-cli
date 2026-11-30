package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ckrvxr/lc-cli/internal/lcsc"
)

func TestYAMLUsesShortFieldNames(t *testing.T) {
	var b bytes.Buffer
	r := lcsc.Result{Items: []lcsc.Item{{Code: "C1", MPN: "A", Pkg: "SOT", SMT: "基础库", Pack: "3000/盘", MOQ: 1, Valid: 2}}}
	if err := YAML(&b, r); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, field := range []string{"mpn:", "pkg:", "smt:", "pack:", "moq:", "valid:"} {
		if !strings.Contains(out, "\n    "+field) {
			t.Errorf("missing %s: %s", field, out)
		}
	}
	for _, field := range []string{"part_number:", "package:", "surface_mount_library:", "packaging:", "minimum_order_quantity:", "available_stock:"} {
		if strings.Contains(out, "\n    "+field) {
			t.Errorf("abbreviated field %s: %s", field, out)
		}
	}
}

func TestYAMLProductDetailFieldOrder(t *testing.T) {
	var b bytes.Buffer
	r := lcsc.Result{Items: []lcsc.Item{{Code: "C1", Category: "芯片", Description: "定时器", Params: "电压=5V", DatasheetURL: "https://example.com/a.pdf"}}}
	if err := YAML(&b, r); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	last := -1
	for _, field := range []string{"cat:", "description:", "params:", "datasheet:"} {
		pos := strings.Index(out, field)
		if pos <= last {
			t.Fatalf("missing or out-of-order %s: %s", field, out)
		}
		last = pos
	}
	if strings.Contains(out, "\n    category:") || strings.Contains(out, "\n    parameters:") {
		t.Fatalf("long field names remain: %s", out)
	}
}

func TestYAMLOmitsInternalID(t *testing.T) {
	var b bytes.Buffer
	if err := YAML(&b, lcsc.Result{Items: []lcsc.Item{{Code: "C1"}}}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "\n    id:") || strings.Contains(b.String(), "48660187") {
		t.Fatalf("internal ID in output: %s", b.String())
	}
}

func TestYAMLDescription(t *testing.T) {
	var b bytes.Buffer
	if err := YAML(&b, lcsc.Result{Items: []lcsc.Item{{Code: "C1", Description: "定时器"}, {Code: "C2"}}}); err != nil {
		t.Fatal(err)
	}
	if strings.Count(b.String(), "description:") != 1 || !strings.Contains(b.String(), "description: 定时器") {
		t.Fatalf("unexpected output: %s", b.String())
	}
}

func TestDatasheetURLInOutput(t *testing.T) {
	for _, tc := range []struct {
		name    string
		render  func(*bytes.Buffer, lcsc.Result) error
		present string
	}{
		{"YAML", func(b *bytes.Buffer, r lcsc.Result) error { return YAML(b, r) }, "datasheet: https://example.com/ds.pdf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			r := lcsc.Result{Items: []lcsc.Item{{Code: "C1", DatasheetURL: "https://example.com/ds.pdf"}}}
			if err := tc.render(&b, r); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(b.String(), tc.present) {
				t.Errorf("missing datasheet: %s", b.String())
			}
			b.Reset()
			r.Items[0].DatasheetURL = ""
			if err := tc.render(&b, r); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(b.String(), "datasheet") {
				t.Errorf("empty datasheet emitted: %s", b.String())
			}
		})
	}
}

func TestYAMLQuotesUnsafeStrings(t *testing.T) {
	for _, input := range []string{"true", "null", "line\nbreak", " leading", "trailing "} {
		t.Run(input, func(t *testing.T) {
			var b bytes.Buffer
			if err := YAML(&b, lcsc.Result{Query: input}); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(b.String(), "query: \"") {
				t.Errorf("unsafe string not quoted: %q", b.String())
			}
		})
	}
}
