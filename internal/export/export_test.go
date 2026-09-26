package export

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/jmlero/app-carta/internal/model"
)

func sample() *model.Model {
	return &model.Model{
		System: model.System{ID: "shop", Name: "shop"},
		Containers: []*model.Container{{
			ID: "api", Name: "@acme/api", Technology: "Go", Path: "api",
			Components: []*model.Component{
				{ID: "api:cmd", Name: "cmd", Path: "api/cmd", Language: "go"},
				{ID: "api:store", Name: "store", Path: "api/store", Language: "go"},
				{ID: "api:auth", Name: "2fa-auth", Path: "api/auth", Language: "go"},
				{ID: "api:tests", Name: "tests", Path: "api/tests", Language: "go", Role: "test"},
			},
		}},
		Externals: []*model.External{{ID: "ext:postgresql", Name: "PostgreSQL", Kind: "database", Libraries: []string{"pgx"}}},
		Relations: []model.Relation{
			{From: "api:cmd", To: "api:store", Weight: 2},
			{From: "api:cmd", To: "api:auth", Weight: 1},
			{From: "api:store", To: "ext:postgresql", Weight: 1},
			{From: "api:store", To: "api", Weight: 1}, // package imported as a whole
			{From: "api:tests", To: "api:auth", Weight: 1},
		},
		Baselines: []model.Baseline{{
			Window: "7d", Rev: "abc1234", Time: time.Now().AddDate(0, 0, -7),
			Components: []string{"api:cmd", "api:store", "api:tests"},
			Relations:  []model.Relation{{From: "api:cmd", To: "api:store", Weight: 1}, {From: "api:store", To: "api:cmd", Weight: 1}},
		}},
	}
}

func TestLikeC4(t *testing.T) {
	var b bytes.Buffer
	LikeC4(&b, sample())
	out := b.String()
	for _, want := range []string{
		"shop = system 'shop'",
		"acmeApi = container '@acme/api'",
		"e2faAuth = component '2fa-auth'", // identifiers may not start with a digit
		"postgreSQL = database 'PostgreSQL'",
		"shop.acmeApi.cmd -> shop.acmeApi.store 'uses (2)'",
		"shop.acmeApi.store -> postgreSQL 'calls (1)'",
		"view cAcmeApi of shop.acmeApi",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("LikeC4 output lacks %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "shop.acmeApi.store -> shop.acmeApi ") {
		t.Errorf("relation from a component to its own container must be skipped")
	}
}

func TestDiff(t *testing.T) {
	d := Diff(sample(), "7d")
	if d == nil {
		t.Fatal("no diff for 7d")
	}
	if len(d.Components) != 1 || d.Components[0] != "api:auth" {
		t.Errorf("new components = %v", d.Components)
	}
	var added []string
	for _, r := range d.Added {
		added = append(added, r.From+">"+r.To)
	}
	// Relations from the test component are not architecture.
	if strings.Join(added, ",") != "api:cmd>api:auth,api:store>api,api:store>ext:postgresql" {
		t.Errorf("added = %v", added)
	}
	if len(d.Removed) != 1 || d.Removed[0].To != "api:cmd" {
		t.Errorf("removed = %+v", d.Removed)
	}
	if len(d.Externals) != 1 {
		t.Errorf("new externals = %v", d.Externals)
	}
	if Diff(sample(), "30d") != nil {
		t.Errorf("expected no diff without a baseline")
	}
}

func TestNearestWindow(t *testing.T) {
	for days, want := range map[float64]string{0.1: "now", 1: "1d", 5: "7d", 14: "7d", 25: "30d", 200: "90d"} {
		if got := NearestWindow(days); got != want {
			t.Errorf("NearestWindow(%v) = %s, want %s", days, got, want)
		}
	}
}
