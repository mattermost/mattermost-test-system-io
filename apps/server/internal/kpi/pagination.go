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

func pageOf[T any](rows []T, page, limit int) CursorPage[T] {
	out := CursorPage[T]{Items: []T{}, TotalCount: len(rows)}
	if limit <= 0 {
		return out
	}
	start := (max(page, 1) - 1) * limit
	if start >= len(rows) {
		return out
	}
	end := min(len(rows), start+limit)
	out.Items = append(out.Items, rows[start:end]...)
	out.HasNext = end < len(rows)
	return out
}
