// dvk-watch operates relative to the workspace root. Only state and footer --fix write files.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
)

const catalogPath = "knowledge-base/_data/catalog.json"

func main() {
	code, err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "dvk-watch:", err)
		os.Exit(2)
	}
	os.Exit(code)
}

// A finding in footer/regex returns 1. A failed check returns 2 to prevent false clean reports.
func run(args []string, in io.Reader, out, diag io.Writer) (int, error) {
	if len(args) == 0 {
		return 2, errors.New("usage: dvk-watch state|hubs|logs|cards|footer|regex [options]")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(diag)
	var path, dir, catalog, today string
	var window int
	var commit, dry, fix, check bool
	switch args[0] {
	case "state":
		fs.StringVar(&path, "state", "", "файл состояния")
		fs.StringVar(&today, "today", "", "YYYY-MM-DD")
		fs.BoolVar(&commit, "commit", false, "зафиксировать после доставки")
		fs.BoolVar(&dry, "dry", os.Getenv("WATCH_DRY") == "1", "не изменять файлы состояния")
	case "logs":
		fs.IntVar(&window, "window", 14, "число последних прогонов")
	case "hubs", "cards":
		fs.StringVar(&dir, "out", "digest/out", "каталог дайджестов")
		if args[0] == "cards" {
			fs.StringVar(&catalog, "catalog", catalogPath, "каталог базы знаний")
			fs.StringVar(&today, "today", "", "не проверять файлы начиная с YYYY-MM-DD")
		}
	case "footer":
		fs.StringVar(&catalog, "catalog", catalogPath, "каталог базы знаний")
		fs.BoolVar(&fix, "fix", false, "обновить числа и дату в подвалах")
		fs.BoolVar(&check, "check", false, "проверить числа")
	case "regex":
	default:
		return 2, fmt.Errorf("неизвестная команда %q", args[0])
	}
	if err := fs.Parse(args[1:]); err != nil {
		return 2, err
	}
	if fs.NArg() != 0 {
		return 2, fmt.Errorf("лишний аргумент %q", fs.Arg(0))
	}
	switch args[0] {
	case "state":
		err := state(path, today, commit, dry, in, out)
		if commit && errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(diag, "фиксировать нечего: отложенного состояния нет")
			return 1, nil
		}
		return 0, err
	case "hubs":
		return 0, hubs(dir, out, diag)
	case "logs":
		return 0, logs(window, out)
	case "cards":
		return 0, cards(dir, catalog, today, out)
	case "footer":
		if check && fix {
			return 2, errors.New("--fix и --check несовместимы")
		}
		return footer(catalog, fix, time.Now().Format(time.DateOnly), out)
	default:
		return guard(out)
	}
}
