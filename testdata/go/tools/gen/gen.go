package gen

import (
	"golang.org/x/tools/go/packages"
	"gopkg.in/yaml.v3"

	"example.com/app/internal/dot"
)

func Run() int { return dot.Dot + len(packages.X) + yaml.Y }
