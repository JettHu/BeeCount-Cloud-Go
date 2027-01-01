package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"

	"github.com/JettHu/BeeCount-Cloud-Go/deploy"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/ops"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/server"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 || len(args) == 1 && args[0] == "serve" {
		server.Run()
		return
	}
	switch args[0] {
	case "version":
		fmt.Println(runtime.Version())
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, s := range info.Settings {
				if s.Key == "vcs.revision" {
					fmt.Println(s.Value)
				}
			}
		}
		return
	case "--help", "help", "-h":
		fmt.Println(`beecount-go serve | version | doctor --data DIR
  init-admin DATA_DIR EMAIL < password-file
  backup create|verify|restore --help
  install VERSION | upgrade VERSION | rollback`)
		return
	}
	var err error
	switch args[0] {
	case "init-admin":
		err = server.InitAdmin(context.Background(), args[1:], os.Stdin)
	case "install", "upgrade", "rollback":
		err = deploy.Run(args)
	default:
		err = ops.Run(context.Background(), args)
	}
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("OK")
}
