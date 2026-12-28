package main

import (
	"testing"

	"example.com/app/internal/store"
	again "example.com/app/internal/store"
	"example.com/app/missing"
)

func TestMain(t *testing.T) { store.Open(); again.Open(); missing.X() }
