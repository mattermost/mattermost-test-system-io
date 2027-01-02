package kpi

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

type testKeysetCursor struct {
	Score float64 `json:"score"`
	ID    string  `json:"id"`
	Ts    int64   `json:"ts"`
}

func TestCursorCodec_RoundTripAndRejectsMalformed(t *testing.T) {
	in := testKeysetCursor{
		Score: 42.5,
		ID:    "550e8400-e29b-41d4-a716-446655440000",
		Ts:    time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC).Unix(),
	}
	tok, err := EncodeCursor(in)
	if err != nil {
		t.Fatalf("EncodeCursor: %v", err)
	}
	if tok == "" || strings.ContainsAny(tok, "+/=") {
		t.Fatalf("cursor token %q is not unpadded base64url", tok)
	}

	got, err := DecodeCursor[testKeysetCursor](tok)
	if err != nil {
		t.Fatalf("DecodeCursor: %v", err)
	}
	if got != in {
		t.Fatalf("DecodeCursor = %+v, want %+v", got, in)
	}

	badTokens := []string{
		"",
		"not!valid!base64",
		base64.RawURLEncoding.EncodeToString([]byte(`{"score":1,"id":"a","ts":1,"extra":true}`)),
		base64.RawURLEncoding.EncodeToString([]byte(`{"score":1,"id":"a","ts":1}{"score":2}`)),
		base64.RawURLEncoding.EncodeToString([]byte(`not-json`)),
		base64.RawURLEncoding.EncodeToString([]byte(`null`)),
		base64.RawURLEncoding.EncodeToString([]byte(`  null  `)),
		strings.Repeat("a", maxCursorLen+1),
	}
	for i, bad := range badTokens {
		if _, err := DecodeCursor[testKeysetCursor](bad); !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("badTokens[%d] err = %v, want ErrInvalidCursor", i, err)
		}
	}
}
func TestPageOf(t *testing.T) {
	rows := []int{1, 2, 3, 4, 5}
	cases := []struct {
		page, limit int
		want        []int
		hasNext     bool
	}{
		{0, 2, []int{1, 2}, true},
		{1, 2, []int{1, 2}, true},
		{2, 2, []int{3, 4}, true},
		{3, 2, []int{5}, false},
		{4, 2, []int{}, false},
		{1, 5, []int{1, 2, 3, 4, 5}, false},
		{1, 0, []int{}, false},
	}
	for _, c := range cases {
		got := pageOf(rows, c.page, c.limit)
		if !slices.Equal(got.Items, c.want) || got.HasNext != c.hasNext || got.TotalCount != len(rows) || got.NextCursor != nil || got.PrevCursor != nil {
			t.Fatalf("pageOf(page=%d, limit=%d) = %+v, want items=%v hasNext=%v", c.page, c.limit, got, c.want, c.hasNext)
		}
	}
}
