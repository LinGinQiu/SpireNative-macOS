package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Standard solo profiles from the audited SpireNet v2.1 checkpoints. The
// character IDs are from the pinned v1.8.0 vocabulary.
type role struct {
	id, flags, tables int
	character, name   string
	potionDiscard     bool
	rewardOrder       bool
}

var roles = [...]role{
	{5, 16775963, 27, "IRONCLAD", "铁甲", false, true},
	{10, 795, 20, "SILENT", "静默猎手", true, false},
	{2, 6939, 21, "DEFECT", "故障机器人", false, true},
	{8, 16775963, 27, "REGENT", "储君", false, true},
	{6, 16775963, 27, "NECROBINDER", "亡灵契约师", false, true},
	{4, 16775963, 27, "FOOL", "愚者", true, true},
}

func (r *role) label() string { return "SpireNative " + r.name }

func (r *role) graphName() string { return strings.ToLower(r.character) + "-fp32.onnx" }

func (r *role) acceptsTables(n int) bool {
	return n == r.tables || (r.tables == 27 && n == 25)
}

func (r *role) summary(hasRules bool) obj {
	tokenizer := obj{"reset_flags": r.flags, "public_history": false, "cycle_ban": hasRules, "rules_mode": "free"}
	return obj{"name": r.label(), "character": r.character, "file": r.label(), "id": r.character,
		"is_dread": false, "tokenizer": tokenizer}
}

func (p *pilot) roleForID(id int) *role {
	for i := range p.roster {
		if p.roster[i].id == id {
			return &p.roster[i]
		}
	}
	return nil
}

func (p *pilot) roleForName(name string) *role {
	name = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(name)), "THE_")
	for i := range p.roster {
		r := &p.roster[i]
		if name == r.character || strings.EqualFold(name, r.label()) || strings.EqualFold(name, r.graphName()) {
			return r
		}
	}
	return nil
}

func (p *pilot) graphFor(r *role) string {
	if len(p.roster) == 1 {
		return p.graph
	}
	return filepath.Join(filepath.Dir(p.graph), r.graphName())
}

func verifyGraphs(p *pilot) error {
	for _, r := range p.roster {
		path := p.graphFor(&r)
		if stat, err := os.Stat(path); err != nil || !stat.Mode().IsRegular() {
			return fmt.Errorf("模型文件不可读：%s", path)
		}
	}
	return nil
}
