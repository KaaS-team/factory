package reviewlearn

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRecordLearnsASuppressRuleAtTheThreshold walks the path `factory review dismiss` calls:
// Learner{Root: "."}.Record. Below the threshold no rule exists; at it a suppress rule applies.
func TestRecordLearnsASuppressRuleAtTheThreshold(t *testing.T) {
	l := Learner{Root: t.TempDir()}
	for i := 0; i < DefaultThreshold; i++ {
		rs, err := l.Rules()
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := rs.Apply("naming"); ok {
			t.Fatalf("rule after %d dismissals, want none below %d", i, DefaultThreshold)
		}
		if err := l.Record(Dismissal{Kind: " Naming ", File: "a.go"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(l.Root, DefaultPath)); err != nil {
		t.Fatalf("rules file not written: %v", err)
	}
	rs, err := l.Rules()
	if err != nil {
		t.Fatal(err)
	}
	r, ok := rs.Apply("NAMING")
	if !ok || r.Action != Suppress || r.Dismissals != DefaultThreshold || r.Confidence != 0.75 {
		t.Fatalf("rule = %+v, ok=%v", r, ok)
	}
}

// TestRecordRewordsWhenDismissalsAgree: dismissals that all give the same wording make a reword rule.
func TestRecordRewordsWhenDismissalsAgree(t *testing.T) {
	l := Learner{Root: t.TempDir(), Threshold: 2}
	for i := 0; i < 2; i++ {
		if err := l.Record(Dismissal{Kind: "style", Reword: "Prefer a clearer name."}); err != nil {
			t.Fatal(err)
		}
	}
	rs, err := l.Rules()
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := rs.Apply("style"); !ok || r.Action != Reword || r.Message != "Prefer a clearer name." {
		t.Fatalf("rule = %+v, ok=%v", r, ok)
	}
}

// TestRecordKeepsHandRulesAndRejectsAnEmptyKind: a hand-written rule for another kind survives
// distillation, and a dismissal without a kind is an error that writes nothing.
func TestRecordKeepsHandRulesAndRejectsAnEmptyKind(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, DefaultPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	hand := "rules:\n  - kind: perf\n    action: suppress\n    confidence: 0.9\n  - kind: weak\n    action: suppress\n    confidence: 0.1\n"
	if err := os.WriteFile(path, []byte(hand), 0o644); err != nil {
		t.Fatal(err)
	}
	l := Learner{Root: root}
	if err := l.Record(Dismissal{Kind: "  "}); err == nil {
		t.Fatal("empty kind accepted")
	}
	if err := l.Record(Dismissal{Kind: "naming"}); err != nil {
		t.Fatal(err)
	}
	rs, err := l.Rules()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rs.Apply("perf"); !ok {
		t.Error("hand-written rule lost")
	}
	if _, ok := rs.Apply("weak"); ok {
		t.Error("rule below MinConfidence applied")
	}
}

// TestParseRulesRejectsBadYAML: the base-ref rules review.Runner reads fail loudly when malformed.
func TestParseRulesRejectsBadYAML(t *testing.T) {
	if _, err := ParseRules([]byte("rules: [")); err == nil {
		t.Fatal("bad YAML accepted")
	}
	l := Learner{Path: filepath.Join(t.TempDir(), "bad.yml")}
	if err := os.WriteFile(l.Path, []byte("rules: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Load(); err == nil {
		t.Fatal("Load accepted bad YAML")
	}
}
