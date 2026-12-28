package main

import "fmt"

import (
	_ "embed"
	. "example.com/app/internal/dot"
	st "example.com/app/internal/store"
	"example.com/app/tools/gen"

	"github.com/acme/kit/v2/log"
	"go.vanity.dev/deep/module/sub"
)

func main() { fmt.Println(Dot, st.Open(), gen.Run(), log.L, sub.S) }
