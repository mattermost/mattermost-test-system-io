package db

import (
	"context"
	"strings"
	"testing"
)

func TestNewPoolWithOptionsRejectsSmallPool(t *testing.T) {
	for _, n := range []int32{-1, 1, MinMaxConns - 1} {
		_, err := NewPoolWithOptions(context.Background(), "postgres://unused/db", PoolOptions{MaxConns: n})
		if err == nil || !strings.Contains(err.Error(), "max conns") {
			t.Fatalf("MaxConns=%d: err = %v, want max conns error", n, err)
		}
	}
}
