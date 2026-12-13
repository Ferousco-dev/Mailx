package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A server that never stops paging must not look like a complete list.
func TestListDomainsErrorsWhenPagingNeverEnds(t *testing.T) {
	n := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		fmt.Fprintf(w, `{"data":[{"id":"d%d","name":"d%d.example"}],"next_cursor":"c%d"}`, n, n, n)
	}))
	defer ts.Close()
	_, err := New(ts.URL, "k", "test").ListDomains(context.Background())
	if err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("err = %v, want an incomplete-list error", err)
	}
}

func TestListDomainsFollowsPagesToTheEnd(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cursor") == "" {
			fmt.Fprint(w, `{"data":[{"id":"d1","name":"a.example"}],"next_cursor":"c1"}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"d2","name":"b.example"}],"next_cursor":null}`)
	}))
	defer ts.Close()
	ds, err := New(ts.URL, "k", "test").ListDomains(context.Background())
	if err != nil || len(ds) != 2 {
		t.Fatalf("got %v, %v", ds, err)
	}
}
