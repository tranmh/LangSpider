package main

import (
	"fmt"

	"example.com/calls/store"
)

type app struct {
	db    *store.DB
	hook  func()
	saver store.Saver
}

func main() {
	a := newApp()
	a.run()
	defer a.stop()
	func() { helper() }() // belongs to main
	fmt.Println("external")
	_ = store.Count(3) // a conversion
}

func newApp() *app { return &app{db: store.Open("x")} }

func (a *app) run() {
	a.db.Get("k")         // field of a known type
	store.Open("y").Get() // result of a function
	a.hook()              // a function value
	a.saver.Save()        // through an interface with two implementations
	a.db.Close()          // promoted from an embedded type
	generic[int](1)
	helper()
	helper()
}

func (a *app) stop() {}

func helper() {}

func generic[T any](t T) { x := missing(); x.Rare() }

var ready = check() // outside of any function

func check() bool { return true }
