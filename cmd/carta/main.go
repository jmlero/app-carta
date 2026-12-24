// Command carta maps a repository as a C4 architecture and shows what
// changed in it.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jmlero/app-carta/internal/export"
	"github.com/jmlero/app-carta/internal/scan"
	"github.com/jmlero/app-carta/internal/server"
)

const usage = `carta — a C4 map of your repository and what changed in it

Usage:
  carta [path]                         open the live map (same as "carta serve")
  carta serve   [path] [--host 127.0.0.1] [--port 4848] [--open]
  carta serve   --projects /projects  choose among projects in a parent directory
  carta summary [path] [--since 7d]    text overview with recent activity
  carta json    [path]                 the model as JSON (for other tools)
  carta export likec4 [path] [-o architecture.c4]
  carta export html   [path] [-o carta.html]

Common flags:
  --days N      days of git history to read (default 90)

Use serve --host 0.0.0.0 when running inside a container.
`

func main() {
	log.SetFlags(0)
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 {
		switch args[0] {
		case "serve", "summary", "json", "export":
			cmd, args = args[0], args[1:]
		case "-h", "--help", "help":
			fmt.Print(usage)
			return
		}
	}
	var err error
	switch cmd {
	case "serve":
		err = runServe(args)
	case "summary":
		err = runSummary(args)
	case "json":
		err = runJSON(args)
	case "export":
		err = runExport(args)
	}
	if err != nil {
		log.Fatalf("carta: %v", err)
	}
}

// parse accepts flags before and after positional arguments.
func parse(fs *flag.FlagSet, args []string) []string {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			os.Exit(2)
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos
		}
		pos, args = append(pos, args[0]), args[1:]
	}
}

func scanner(pos []string, days int) (*scan.Scanner, error) {
	root := "."
	if len(pos) > 0 {
		root = pos[0]
	}
	return scan.New(root, days)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	host := fs.String("host", "127.0.0.1", "host to listen on (0.0.0.0 for containers)")
	port := fs.Int("port", 4848, "port to listen on")
	projects := fs.String("projects", "", "parent directory of projects to choose from")
	open := fs.Bool("open", false, "open the browser")
	days := fs.Int("days", 90, "days of git history")
	pos := parse(fs, args)
	var root string
	var handler http.Handler
	if *projects != "" {
		if len(pos) != 0 {
			return fmt.Errorf("cannot combine --projects with a project path")
		}
		srv, err := server.NewProjects(*projects, *days)
		if err != nil {
			return err
		}
		root, handler = srv.Root, srv.Handler()
	} else {
		s, err := scanner(pos, *days)
		if err != nil {
			return err
		}
		root, handler = s.Root, server.New(s).Handler()
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(*host, strconv.Itoa(*port)))
	if errors.Is(err, syscall.EADDRINUSE) {
		ln, err = net.Listen("tcp", net.JoinHostPort(*host, "0"))
	}
	if err != nil {
		return err
	}
	url := "http://" + ln.Addr().String()
	log.Printf("carta: mapping %s\ncarta: open %s", root, url)
	if *open {
		openBrowser(url)
	}
	return http.Serve(ln, handler)
}

func runSummary(args []string) error {
	fs := flag.NewFlagSet("summary", flag.ExitOnError)
	since := fs.String("since", "7d", "activity window: 24h, 7d, 2w, 30d")
	days := fs.Int("days", 90, "days of git history")
	s, err := scanner(parse(fs, args), *days)
	if err != nil {
		return err
	}
	d, err := parseSince(*since)
	if err != nil {
		return err
	}
	m, err := s.Scan()
	if err != nil {
		return err
	}
	export.Summary(os.Stdout, m, time.Now().Add(-d), "last "+*since)
	return nil
}

func runJSON(args []string) error {
	fs := flag.NewFlagSet("json", flag.ExitOnError)
	days := fs.Int("days", 90, "days of git history")
	s, err := scanner(parse(fs, args), *days)
	if err != nil {
		return err
	}
	m, err := s.Scan()
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(m)
}

func runExport(args []string) error {
	if len(args) == 0 || (args[0] != "likec4" && args[0] != "html") {
		return fmt.Errorf("export needs a format: likec4 or html")
	}
	format := args[0]
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	out := fs.String("o", "", "output file (default: stdout for likec4, carta.html for html)")
	days := fs.Int("days", 90, "days of git history")
	s, err := scanner(parse(fs, args[1:]), *days)
	if err != nil {
		return err
	}
	m, err := s.Scan()
	if err != nil {
		return err
	}
	var w io.Writer = os.Stdout
	if format == "html" && *out == "" {
		*out = "carta.html"
	}
	if *out != "" {
		f, err := os.Create(*out)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
		defer log.Printf("carta: wrote %s", *out)
	}
	if format == "likec4" {
		export.LikeC4(w, m)
		return nil
	}
	page, err := server.StandaloneHTML(m)
	if err != nil {
		return err
	}
	_, err = w.Write(page)
	return err
}

func parseSince(s string) (time.Duration, error) {
	if len(s) < 2 {
		return 0, fmt.Errorf("invalid --since %q", s)
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil {
		return 0, fmt.Errorf("invalid --since %q", s)
	}
	switch strings.ToLower(s[len(s)-1:]) {
	case "h":
		return time.Duration(n) * time.Hour, nil
	case "d":
		return time.Duration(n) * 24 * time.Hour, nil
	case "w":
		return time.Duration(n) * 7 * 24 * time.Hour, nil
	}
	return 0, fmt.Errorf("invalid --since %q (use h, d or w)", s)
}

func openBrowser(url string) {
	name := "xdg-open"
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name = "explorer"
	}
	_ = exec.Command(name, url).Start()
}
