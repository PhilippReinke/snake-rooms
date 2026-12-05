package main

import (
	"encoding/hex"
	"testing"
)

func TestPBKDF2Vector(t *testing.T) {
	got := derivePassword([]byte("password"), []byte("salt"), 2)
	want := "ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43"
	if hex.EncodeToString(got) != want {
		t.Fatalf("got %x, want %s", got, want)
	}
}
