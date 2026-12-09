package terralink

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// NodeDef describes an ordered step. Only optionally restricts it to a caller-defined source.
type NodeDef struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Phase string `json:"phase"`
	Only  string `json:"only,omitempty"`
}

// Nodes are the stages observed by Jinggou in DJI Terra. Clients may reference them by key.
var Nodes = []NodeDef{
	{Key: "terraCreate", Label: "创建 Terra 工程", Phase: "Terra"},
	{Key: "terraImport", Label: "导入照片", Phase: "Terra"},
	{Key: "terraSubmit", Label: "提交重建", Phase: "Terra"},
	{Key: "reconstruct", Label: "三维重建", Phase: "Terra"},
}

var nodeKey = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)

func IsTerraNode(key string) bool {
	return slices.ContainsFunc(Nodes, func(n NodeDef) bool { return n.Key == key })
}

func declaredTopology(defs []NodeDef) ([]NodeDef, error) {
	if len(defs) > 128 {
		return nil, errors.New("拓扑最多可声明 128 个节点")
	}
	out := make([]NodeDef, 0, len(defs)+len(Nodes))
	seen := make(map[string]bool)
	addedTerra := false
	for _, def := range defs {
		if !nodeKey.MatchString(def.Key) || seen[def.Key] {
			return nil, fmt.Errorf("节点标识无效或重复：%q", def.Key)
		}
		seen[def.Key] = true
		if IsTerraNode(def.Key) {
			if !addedTerra {
				out = append(out, Nodes...)
				addedTerra = true
			}
			continue
		}
		def.Label, def.Phase = strings.TrimSpace(def.Label), strings.TrimSpace(def.Phase)
		if def.Label == "" || def.Phase == "" {
			return nil, fmt.Errorf("节点 %q 需要 label 和 phase", def.Key)
		}
		out = append(out, def)
	}
	if !addedTerra {
		out = append(out, Nodes...)
	}
	return out, nil
}

// Older clients have no declaration. Preserve their observed steps in first-seen order.
func observedTopology(r *Run) []NodeDef {
	keys := make([]string, 0, len(r.Nodes))
	for key := range r.Nodes {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := r.Nodes[keys[i]].StartedAt, r.Nodes[keys[j]].StartedAt
		if a == nil || b == nil {
			if a != b {
				return a != nil
			}
		} else if !a.Equal(*b) {
			return a.Before(*b)
		}
		return keys[i] < keys[j]
	})
	var defs []NodeDef
	terraAdded := false
	for _, key := range keys {
		if IsTerraNode(key) {
			if !terraAdded {
				defs = append(defs, Nodes...)
				terraAdded = true
			}
		} else {
			defs = append(defs, NodeDef{Key: key, Label: key, Phase: "接入程序"})
		}
	}
	if !terraAdded {
		defs = append(defs, Nodes...)
	}
	return defs
}
