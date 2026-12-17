package main

import "testing"

func TestUUID(t *testing.T) {
	if uuid("alice", "abc123") != "09c57a31-8123-544f-b6be-dca4f403a384" {
		t.Fatalf("unexpected UUID: %s", uuid("alice", "abc123"))
	}
	if uuid("alice", "abc123") == uuid("bob", "abc123") {
		t.Fatal("user collision")
	}
}
