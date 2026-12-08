package kpi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	// DefaultKeysetLimit is the default page size for redesigned keyset-paginated KPI endpoints.
	DefaultKeysetLimit = 25
	// MaxKeysetLimit caps page size for keyset-paginated KPI endpoints.
	MaxKeysetLimit = 100
	maxCursorLen   = 4096
	cursorDirNext  = "next"
	cursorDirPrev  = "prev"
)

func isValidCursorDir(dir string) bool {
	return dir == "" || dir == cursorDirNext || dir == cursorDirPrev
}

// ErrInvalidCursor indicates a malformed or corrupt pagination cursor.
var ErrInvalidCursor = errors.New("invalid pagination cursor")

// CursorPage wraps a keyset-paginated slice of items with opaque cursor tokens.
type CursorPage[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
	PrevCursor *string `json:"prev_cursor"`
	HasNext    bool    `json:"has_next"`
	TotalCount int     `json:"total_count"`
}

// EncodeCursor serializes an arbitrary keyset cursor payload into an opaque URL-safe base64 token.
func EncodeCursor(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // keep <>& in name-sort keys at 1 byte each
	if err := enc.Encode(v); err != nil {
		return "", fmt.Errorf("encode cursor: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
	if len(encoded) > maxCursorLen {
		return "", fmt.Errorf("encode cursor: length %d exceeds max %d", len(encoded), maxCursorLen)
	}
	return encoded, nil
}

// DecodeCursor validates and decodes an opaque URL-safe base64 cursor into T.
// Unknown fields or trailing tokens are rejected with ErrInvalidCursor.
func DecodeCursor[T any](raw string) (T, error) {
	var zero T
	if raw == "" || len(raw) > maxCursorLen {
		return zero, ErrInvalidCursor
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return zero, fmt.Errorf("%w: base64 decode: %w", ErrInvalidCursor, err)
	}
	if bytes.Equal(bytes.TrimSpace(decoded), []byte("null")) {
		return zero, fmt.Errorf("%w: null cursor", ErrInvalidCursor)
	}
	dec := json.NewDecoder(bytes.NewReader(decoded))
	dec.DisallowUnknownFields()
	var out T
	if err := dec.Decode(&out); err != nil {
		return zero, fmt.Errorf("%w: json decode: %w", ErrInvalidCursor, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return zero, fmt.Errorf("%w: trailing token", ErrInvalidCursor)
	}
	return out, nil
}

func sliceCursorPage[R any, C any](
	filtered []R,
	hasCur, isPrev bool,
	limit int,
	before, after func(R) bool,
	makeCursor func(row R, dir string) C,
) CursorPage[R] {
	page, err := sliceCursorPageErr(filtered, hasCur, isPrev, limit, before, after, makeCursor)
	if err != nil {
		return CursorPage[R]{
			Items:      []R{},
			TotalCount: len(filtered),
		}
	}
	return page
}

func sliceCursorPageErr[R any, C any](
	filtered []R,
	hasCur, isPrev bool,
	limit int,
	before, after func(R) bool,
	makeCursor func(row R, dir string) C,
) (CursorPage[R], error) {
	page := CursorPage[R]{
		Items:      []R{},
		TotalCount: len(filtered),
	}
	if limit <= 0 {
		return page, nil
	}

	var startIdx, end int
	if hasCur && isPrev {
		end = len(filtered)
		for i, r := range filtered {
			if !before(r) {
				end = i
				break
			}
		}
		if end == 0 {
			return page, nil
		}
		startIdx = max(0, end-limit)
		page.HasNext = end < len(filtered)
	} else {
		startIdx = 0
		if hasCur {
			startIdx = len(filtered)
			for i, r := range filtered {
				if after(r) {
					startIdx = i
					break
				}
			}
		}
		if startIdx >= len(filtered) {
			return page, nil
		}
		end = min(len(filtered), startIdx+limit)
		page.HasNext = end < len(filtered)
	}

	page.Items = append(page.Items, filtered[startIdx:end]...)
	if page.HasNext && len(page.Items) > 0 {
		last := page.Items[len(page.Items)-1]
		tok, err := EncodeCursor(makeCursor(last, ""))
		if err != nil {
			return CursorPage[R]{}, fmt.Errorf("encode next cursor: %w", err)
		}
		page.NextCursor = &tok
	}
	if startIdx > 0 && len(page.Items) > 0 {
		first := page.Items[0]
		tok, err := EncodeCursor(makeCursor(first, cursorDirPrev))
		if err != nil {
			return CursorPage[R]{}, fmt.Errorf("encode prev cursor: %w", err)
		}
		page.PrevCursor = &tok
	}
	return page, nil
}
