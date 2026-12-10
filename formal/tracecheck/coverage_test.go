package main

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"
)

// TestStepsCoverCode checks that every step the code logs (internal/server, assets/js/oui.js)
// is a kind of some model's steps or listed as not modelled, and that every listed kind is
// still logged, so the coverage report cannot miss a step or count one that no longer exists.
func TestStepsCoverCode(t *testing.T) {
	root := filepath.Join("..", "..")
	logged := map[string]bool{}
	goFiles, _ := filepath.Glob(filepath.Join(root, "internal", "server", "*.go"))
	logRe := regexp.MustCompile(`(?:\.log|traceLocked|traceLog)\("((?:fs|ss|wc|views)\.[a-z.]+)"`)
	actorRe := regexp.MustCompile(`setPageAs\("([a-z]+)"`)
	for _, f := range goFiles {
		if filepath.Ext(f) != ".go" || regexp.MustCompile(`_test\.go$`).MatchString(f) {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range logRe.FindAllStringSubmatch(string(b), -1) {
			if m[1] != "fs.setpage" {
				logged[m[1]] = true
			}
		}
		for _, m := range actorRe.FindAllStringSubmatch(string(b), -1) {
			logged["fs.setpage("+m[1]+")"] = true
		}
	}
	js, err := os.ReadFile(filepath.Join(root, "assets", "js", "oui.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`\btrace\("([a-z]+)"`).FindAllStringSubmatch(string(js), -1) {
		logged["b."+m[1]] = true
	}
	if len(logged) < 30 {
		t.Fatalf("found only %d logged steps in the sources; the patterns of this test are out of date", len(logged))
	}
	known := map[string]bool{}
	for _, ks := range modelSteps {
		for _, k := range ks {
			known[k.name] = true
		}
	}
	for _, k := range notModelled {
		known[k] = true
	}
	var unknown, gone []string
	for k := range logged {
		if !known[k] {
			unknown = append(unknown, k)
		}
	}
	for k := range known {
		if !logged[k] {
			gone = append(gone, k)
		}
	}
	sort.Strings(unknown)
	sort.Strings(gone)
	if len(unknown) > 0 {
		t.Errorf("the code logs steps formal/tracecheck/coverage.go does not list (add them to modelSteps or notModelled): %v", unknown)
	}
	if len(gone) > 0 {
		t.Errorf("coverage.go lists steps the code no longer logs: %v", gone)
	}
}
