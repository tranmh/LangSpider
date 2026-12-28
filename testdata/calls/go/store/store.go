package store

import "strings"

type Count int

type Saver interface{ Save() error }

type base struct{}

func (b base) Close() {}

type DB struct {
	base
	name string
}

func Open(name string) *DB { return &DB{name: strings.ToLower(name)} }

func (d *DB) Get(keys ...string) string { return d.lookup(keys) }

func (d *DB) lookup(keys []string) string { return strings.Join(keys, "") }

func (d *DB) Save() error { return nil }

func (d *DB) Rare() {}

type memory struct{}

func (memory) Save() error { return nil }
