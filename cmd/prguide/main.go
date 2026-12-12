// Command prguide walks a person through a pull request with an agent as
// their guide.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"golang.org/x/term"

	"github.com/jordanbyron/prguide/internal/cli"
	"github.com/jordanbyron/prguide/internal/command"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	dir, err := os.Getwd()
	if err != nil {
		fail(err)
	}
	self, err := os.Executable()
	if err != nil {
		fail(err)
	}
	home, _ := os.UserHomeDir()
	app := &cli.App{
		Run: command.Exec{}, Getenv: os.Getenv, Dir: dir, Home: home, Self: self,
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		Foreground: command.Foreground,
		RunWithEnv: command.RunEnv,
		// A character device is not enough: /dev/null is one, and an agent's
		// tool runner often hands that to the commands it starts.
		IsTerminal: func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
	}
	if err := app.Execute(ctx, os.Args[1:]); err != nil {
		stop()
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "prguide:", err)
	os.Exit(1)
}
