package lcsc

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type responseTransport string

func (r responseTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(r))), Header: make(http.Header)}, nil
}

func TestSearchDatasheetURL(t *testing.T) {
	cases := []struct {
		name, files, want string
	}{
		{"manufacturer HTTPS", `[{"fileType":"pdf_property","detailVOList":[{"linkAddress":"https://www.ti.com/ds.pdf"}]}]`, "https://www.ti.com/ds.pdf"},
		{"HTTP", `[{"fileType":"pdf_property","detailVOList":[{"linkAddress":"http://example.com/ds.pdf"}]}]`, "http://example.com/ds.pdf"},
		{"later valid entry", `[{"fileType":"other","detailVOList":[{"linkAddress":"https://example.com/wrong.pdf"}]},{"fileType":"pdf_property","detailVOList":[{"linkAddress":"/relative"},{"linkAddress":"https://example.com/right.pdf"}]}]`, "https://example.com/right.pdf"},
		{"protected file URL", `[{"fileType":"pdf_property","detailVOList":[{"fileUrl":"/upload/public/pdf/source/file.pdf"}]}]`, ""},
		{"absolute file URL is ignored", `[{"fileType":"pdf_property","detailVOList":[{"fileUrl":"https://example.com/file.pdf"}]}]`, ""},
		{"invalid scheme", `[{"fileType":"pdf_property","detailVOList":[{"linkAddress":"ftp://example.com/file.pdf"}]}]`, ""},
		{"missing host", `[{"fileType":"pdf_property","detailVOList":[{"linkAddress":"https:///file.pdf"}]}]`, ""},
		{"no files", `[]`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := New("")
			c.HTTP = &http.Client{Transport: responseTransport(`{"code":200,"result":{"searchResult":{"productRecordList":[{"productVO":{"fileTypeVOList":` + tc.files + `}}]}}}`)}
			items, _, _, err := c.Search(context.Background(), Query{})
			if err != nil {
				t.Fatal(err)
			}
			if got := items[0].DatasheetURL; got != tc.want {
				t.Errorf("DatasheetURL = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestSearchProductDescription(t *testing.T) {
	c := New("")
	c.HTTP = &http.Client{Transport: responseTransport(`{"code":200,"result":{"searchResult":{"productRecordList":[{"lightProductIntro":"<SPAN CLASS='LUCENE_HIGHLIGHT_CLASS'>NE555</SPAN> 电压 &lt; 5V","productVO":{"productCode":"C1"}},{"productVO":{"productCode":"C2"}}],"totalCount":2,"countPage":1}}}`)}
	items, _, _, err := c.Search(context.Background(), Query{Keyword: "NE555"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Description != "NE555 电压 < 5V" || items[1].Description != "" {
		t.Fatalf("unexpected descriptions: %+v", items)
	}
}

func TestSearchRejectsMissingProductList(t *testing.T) {
	c := New("")
	c.HTTP = &http.Client{Transport: responseTransport(`{"code":200,"result":{"searchResult":{"totalCount":0}}}`)}
	_, _, _, err := c.Search(context.Background(), Query{Keyword: "test"})
	if !errors.Is(err, ErrSchema) {
		t.Fatalf("error = %v; want schema error", err)
	}
}
