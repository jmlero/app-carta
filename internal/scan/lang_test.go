package scan

import (
	"reflect"
	"testing"
)

func TestLanguageOf(t *testing.T) {
	cases := map[string]string{
		"a/b.ts": langTS, "a/b.tsx": langTS, "a/b.d.ts": "", "x.js": langJS, "x.min.js": "",
		"main.go": langGo, "pkg/mod.py": langPy, "README.md": "",
	}
	for p, want := range cases {
		if got := languageOf(p); got != want {
			t.Errorf("languageOf(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestIsTest(t *testing.T) {
	cases := []struct {
		path, lang string
		want       bool
	}{
		{"x/auth_test.go", langGo, true},
		{"x/auth.go", langGo, false},
		{"tests/helpers.py", langPy, true},
		{"pkg/test_api.py", langPy, true},
		{"src/button.test.tsx", langTS, true},
		{"src/__tests__/a.ts", langTS, true},
		{"src/latest.ts", langTS, false},
	}
	for _, c := range cases {
		if got := isTest(c.path, c.lang); got != c.want {
			t.Errorf("isTest(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}

func TestCountLOC(t *testing.T) {
	goSrc := "package a\n\n// comment\n/* block\n still */\nfunc f() {} /* trailing */\n\n"
	if n, lines := countLOC([]byte(goSrc), langGo); n != 2 || lines != 7 {
		t.Errorf("go counts = %d LOC, %d lines, want 2 and 7", n, lines)
	}
	pySrc := "# header\nimport os\n\n\ndef f():\n    return 1  # inline\n"
	if n, lines := countLOC([]byte(pySrc), langPy); n != 3 || lines != 6 {
		t.Errorf("python counts = %d LOC, %d lines, want 3 and 6", n, lines)
	}
}

func TestTSImports(t *testing.T) {
	src := `import React from 'react';
import { a,
  b } from "./multi";
import './side-effect.css';
export * from '../re-export';
const lazy = import('./lazy');
const req = require("legacy");
`
	got := tsImports([]byte(src))
	want := []string{"react", "./multi", "../re-export", "./side-effect.css", "./lazy", "legacy"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tsImports = %q, want %q", got, want)
	}
}

func TestPyImports(t *testing.T) {
	src := `import os, json as j
from worker.llm import client, prompts
from . import sibling
from ..pkg.mod import (
    a,
    b,  # comment
)
`
	got := pyImports([]byte(src))
	want := []pyImport{
		{Module: "os"}, {Module: "json"},
		{Module: "worker.llm", Names: []string{"client", "prompts"}},
		{Level: 1, Names: []string{"sibling"}},
		{Level: 2, Module: "pkg.mod", Names: []string{"a", "b"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("pyImports =\n%+v\nwant\n%+v", got, want)
	}
}

func TestGoImports(t *testing.T) {
	pkg, imps := goImports([]byte("package main\n\nimport (\n\t\"fmt\"\n\tx \"example.com/mod/x\"\n)\n"))
	if pkg != "main" || !reflect.DeepEqual(imps, []string{"fmt", "example.com/mod/x"}) {
		t.Errorf("goImports = %q %q", pkg, imps)
	}
}

func TestMatchSystem(t *testing.T) {
	cases := map[string]string{
		"github.com/jackc/pgx/v5/pgxpool": "postgresql",
		"@aws-sdk/client-s3":              "s3",
		"@aws-sdk/client-sqs":             "aws",
		"google.cloud.storage":            "gcp",
		"github.com/go-chi/chi/v5":        "", // not the GitHub API
		"redis":                           "redis",
	}
	for imp, want := range cases {
		got := ""
		if ks := matchSystem(imp); ks != nil {
			got = ks.ID
		}
		if got != want {
			t.Errorf("matchSystem(%q) = %q, want %q", imp, got, want)
		}
	}
}

func TestDetectAgent(t *testing.T) {
	cases := map[string]string{
		"Claude <noreply@anthropic.com>":             "Claude",
		"dependabot[bot]":                            "Bot",
		"Jane <jane@example.com>":                    "",
		"Campbell <campbell@example.com>":            "", // "amp" inside a word
		"Copilot <copilot@users.noreply.github.com>": "Copilot",
	}
	for id, want := range cases {
		if got := DetectAgent(id); got != want {
			t.Errorf("DetectAgent(%q) = %q, want %q", id, got, want)
		}
	}
}
