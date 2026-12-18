package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/tetedu/tuitio-backend/internal/store"
)

func TestActivityFilters(t *testing.T) {
	st := newTestStoreForAPI(t)
	t.Cleanup(st.Close)
	for _, a := range []struct {
		ledger              int64
		tx, contract, event string
	}{
		{100, "tx1", "registry", "institution_registered"},
		{101, "tx2", "registry", "institution_verified"},
		{102, "tx3", "escrow", "grant_created"},
		{103, "tx4", "escrow", "term_attested"},
		{104, "tx5", "escrow", "grant_created"},
		{105, "tx6", "escrow", "grant_created"},
	} {
		if err := st.RecordActivity(context.Background(), a.ledger, a.tx, a.contract, a.event, map[string]any{}); err != nil {
			t.Fatalf("seed %s: %v", a.tx, err)
		}
	}
	mux := New(st).Routes()

	// collect follows next_cursor one row at a time, so every case also proves
	// that the filter holds across page boundaries.
	collect := func(t *testing.T, query string) []string {
		t.Helper()
		var got []string
		cursor := ""
		for range 20 {
			req := httptest.NewRequest(http.MethodGet, "/api/activity?limit=1&"+query+"&cursor="+url.QueryEscape(cursor), nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			var page struct {
				Items      []store.Activity `json:"items"`
				NextCursor string           `json:"next_cursor"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
				t.Fatalf("decode: %v", err)
			}
			for _, a := range page.Items {
				got = append(got, a.TxHash)
			}
			if page.NextCursor == "" {
				return got
			}
			cursor = page.NextCursor
		}
		t.Fatal("pagination did not terminate")
		return nil
	}

	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"no filter", "", []string{"tx6", "tx5", "tx4", "tx3", "tx2", "tx1"}},
		{"contract", "contract=registry", []string{"tx2", "tx1"}},
		{"event", "event=grant_created", []string{"tx6", "tx5", "tx3"}},
		{"from ledger is inclusive", "from_ledger=104", []string{"tx6", "tx5"}},
		{"to ledger is inclusive", "to_ledger=101", []string{"tx2", "tx1"}},
		{"zero bound is a bound", "to_ledger=0", nil},
		{"single ledger", "from_ledger=103&to_ledger=103", []string{"tx4"}},
		{"all combined", "contract=escrow&event=grant_created&from_ledger=102&to_ledger=104", []string{"tx5", "tx3"}},
		{"filters are ANDed", "contract=registry&event=grant_created", nil},
		{"unknown event", "event=nope", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := collect(t, tc.query); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Bad ledger bounds are rejected before the store is touched, so a nil store is
// safe here.
func TestActivityInvalidLedgerRangeReturns400(t *testing.T) {
	mux := New(nil).Routes()
	for _, query := range []string{
		"from_ledger=abc", "to_ledger=abc", "from_ledger=-1", "to_ledger=-1",
		"from_ledger=1.5", "to_ledger=99999999999999999999", "from_ledger=10&to_ledger=9",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/activity?"+query, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", query, rec.Code)
		}
	}
}
