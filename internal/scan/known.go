package scan

import "strings"

// knownSystem maps client libraries to the external system they talk to.
type knownSystem struct {
	ID, Name, Kind string
	Libs           []string
	Engines        []string // for a generic client: the systems it may be talking to
}

var knownSystems = []knownSystem{
	{"postgresql", "PostgreSQL", "database", []string{"pg", "postgres", "@neondatabase/serverless", "github.com/lib/pq", "github.com/jackc/pgx", "psycopg2", "psycopg", "asyncpg"}, nil},
	{"mysql", "MySQL", "database", []string{"mysql", "mysql2", "github.com/go-sql-driver/mysql", "pymysql", "MySQLdb"}, nil},
	{"sqlite", "SQLite", "database", []string{"sqlite3", "better-sqlite3", "bun:sqlite", "github.com/mattn/go-sqlite3", "modernc.org/sqlite", "aiosqlite"}, nil},
	{"mongodb", "MongoDB", "database", []string{"mongodb", "mongoose", "go.mongodb.org/mongo-driver", "pymongo", "motor"}, nil},
	{"redis", "Redis", "database", []string{"redis", "ioredis", "@upstash/redis", "github.com/redis/go-redis", "github.com/go-redis/redis", "bullmq"}, nil},
	{"sql", "SQL database", "database", []string{"@prisma/client", "drizzle-orm", "typeorm", "sequelize", "knex", "kysely", "gorm.io/gorm", "github.com/jmoiron/sqlx", "database/sql", "sqlalchemy", "sqlmodel", "peewee", "tortoise"}, []string{"postgresql", "mysql", "sqlite"}},
	{"elasticsearch", "Elasticsearch", "database", []string{"@elastic/elasticsearch", "elasticsearch", "github.com/elastic/go-elasticsearch"}, nil},
	{"dynamodb", "DynamoDB", "database", []string{"@aws-sdk/client-dynamodb", "@aws-sdk/lib-dynamodb"}, nil},
	{"supabase", "Supabase", "system", []string{"@supabase/supabase-js", "supabase"}, nil},
	{"firebase", "Firebase", "system", []string{"firebase", "firebase-admin"}, nil},
	{"kafka", "Kafka", "queue", []string{"kafkajs", "github.com/segmentio/kafka-go", "github.com/confluentinc/confluent-kafka-go", "confluent_kafka", "kafka", "aiokafka"}, nil},
	{"rabbitmq", "RabbitMQ", "queue", []string{"amqplib", "pika", "aio_pika", "github.com/rabbitmq/amqp091-go", "github.com/streadway/amqp"}, nil},
	{"nats", "NATS", "queue", []string{"nats", "github.com/nats-io/nats.go"}, nil},
	{"anthropic", "Anthropic API", "system", []string{"@anthropic-ai/sdk", "@ai-sdk/anthropic", "anthropic", "github.com/anthropics/anthropic-sdk-go"}, nil},
	{"openai", "OpenAI API", "system", []string{"openai", "@ai-sdk/openai", "github.com/sashabaranov/go-openai", "github.com/openai/openai-go"}, nil},
	{"stripe", "Stripe", "system", []string{"stripe", "@stripe/stripe-js", "github.com/stripe/stripe-go"}, nil},
	{"aws", "AWS", "system", []string{"@aws-sdk", "aws-sdk", "boto3", "botocore", "aioboto3", "github.com/aws/aws-sdk-go", "github.com/aws/aws-sdk-go-v2"}, nil},
	{"gcp", "Google Cloud", "system", []string{"@google-cloud", "google.cloud", "cloud.google.com/go"}, nil},
	{"azure", "Azure", "system", []string{"@azure", "azure"}, nil},
	{"github", "GitHub API", "system", []string{"@octokit", "octokit", "github.com/google/go-github", "github"}, nil},
	{"slack", "Slack", "system", []string{"@slack", "slack_sdk", "slack_bolt", "github.com/slack-go/slack"}, nil},
	{"sentry", "Sentry", "system", []string{"@sentry", "sentry_sdk", "github.com/getsentry/sentry-go"}, nil},
	{"twilio", "Twilio", "system", []string{"twilio"}, nil},
	{"sendgrid", "SendGrid", "system", []string{"@sendgrid/mail", "sendgrid"}, nil},
	{"s3", "S3", "database", []string{"@aws-sdk/client-s3", "minio"}, nil},
}

// matchSystem finds the external system behind an import, most specific
// library first (so @aws-sdk/client-s3 is S3, not AWS).
func matchSystem(imp string) *knownSystem {
	var best *knownSystem
	bestLen := 0
	for i := range knownSystems {
		for _, lib := range knownSystems[i].Libs {
			if libMatches(imp, lib) && len(lib) > bestLen {
				best, bestLen = &knownSystems[i], len(lib)
			}
		}
	}
	return best
}

func libMatches(imp, lib string) bool {
	if imp == lib {
		return true
	}
	if !strings.HasPrefix(imp, lib) {
		return false
	}
	next := imp[len(lib)]
	// "." separates Python submodules; Go and npm paths use "/".
	return next == '/' || (next == '.' && !strings.Contains(imp, "/"))
}

// framework gives a container its technology label and shape.
type framework struct {
	Lib, Name, Shape string
}

// Order matters: the first framework found wins (Next.js before React).
var frameworks = []framework{
	{"next", "Next.js", "web"}, {"nuxt", "Nuxt", "web"}, {"@sveltejs/kit", "SvelteKit", "web"}, {"@remix-run/react", "Remix", "web"},
	{"@angular/core", "Angular", "web"}, {"react", "React", "web"}, {"vue", "Vue", "web"}, {"svelte", "Svelte", "web"}, {"solid-js", "Solid", "web"},
	{"electron", "Electron", "app"}, {"react-native", "React Native", "app"},
	{"@nestjs/core", "NestJS", "service"}, {"express", "Express", "service"}, {"fastify", "Fastify", "service"}, {"hono", "Hono", "service"}, {"koa", "Koa", "service"},
	{"@modelcontextprotocol/sdk", "MCP server", "service"},
	{"github.com/gin-gonic/gin", "Gin", "service"}, {"github.com/labstack/echo", "Echo", "service"}, {"github.com/go-chi/chi", "chi", "service"},
	{"github.com/gofiber/fiber", "Fiber", "service"}, {"github.com/gorilla/mux", "gorilla/mux", "service"}, {"google.golang.org/grpc", "gRPC", "service"},
	{"github.com/spf13/cobra", "Cobra", "cli"}, {"github.com/urfave/cli", "urfave/cli", "cli"}, {"github.com/charmbracelet/bubbletea", "Bubble Tea", "cli"},
	{"fastapi", "FastAPI", "service"}, {"django", "Django", "service"}, {"flask", "Flask", "service"}, {"starlette", "Starlette", "service"},
	{"streamlit", "Streamlit", "web"}, {"typer", "Typer", "cli"}, {"click", "Click", "cli"},
	{"commander", "Commander", "cli"}, {"yargs", "yargs", "cli"},
}

var languageNames = map[string]string{langTS: "TypeScript", langJS: "JavaScript", langGo: "Go", langPy: "Python", langSvelte: "Svelte", langVue: "Vue"}

// agentMarkers detect coding agents in commit authors and Co-authored-by trailers.
var agentMarkers = []struct{ Marker, Name string }{
	{"claude", "Claude"}, {"anthropic", "Claude"}, {"codex", "Codex"}, {"openai", "Codex"},
	{"copilot", "Copilot"}, {"cursor", "Cursor"}, {"devin", "Devin"}, {"aider", "Aider"},
	{"gemini", "Gemini"}, {"jules", "Jules"}, {"amp", "Amp"}, {"[bot]", "Bot"},
}

// DetectAgent returns the coding agent named in any of the given identities.
func DetectAgent(identities ...string) string {
	for _, id := range identities {
		id = strings.ToLower(id)
		for _, a := range agentMarkers {
			if a.Marker == "amp" {
				if strings.Contains(id, "ampcode") || strings.HasPrefix(id, "amp ") || id == "amp" {
					return a.Name
				}
				continue
			}
			if strings.Contains(id, a.Marker) {
				return a.Name
			}
		}
	}
	return ""
}

// pyStdlib lists top-level standard library modules so they are not
// mistaken for third-party dependencies.
var pyStdlib = setOf("__future__", "abc", "argparse", "array", "ast", "asyncio", "base64", "bisect", "builtins", "calendar",
	"collections", "concurrent", "configparser", "contextlib", "contextvars", "copy", "csv", "ctypes", "dataclasses", "datetime",
	"decimal", "difflib", "email", "enum", "errno", "fnmatch", "fractions", "functools", "gc", "getpass", "glob", "gzip", "hashlib",
	"heapq", "hmac", "html", "http", "importlib", "inspect", "io", "ipaddress", "itertools", "json", "keyword", "logging", "lzma",
	"math", "mimetypes", "multiprocessing", "numbers", "operator", "os", "pathlib", "pickle", "platform", "pprint", "queue", "random",
	"re", "secrets", "select", "shlex", "shutil", "signal", "site", "socket", "sqlite3", "ssl", "stat", "statistics", "string",
	"struct", "subprocess", "sys", "sysconfig", "tarfile", "tempfile", "textwrap", "threading", "time", "timeit", "tkinter", "token",
	"tokenize", "tomllib", "traceback", "types", "typing", "unicodedata", "unittest", "urllib", "uuid", "venv", "warnings", "weakref",
	"xml", "zipfile", "zlib", "zoneinfo", "typing_extensions")

func setOf(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}
