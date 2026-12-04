package flowx

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"testing"

	"github.com/LerkoX/flowx/core"
)

// TestRuntimeImpl_ResetFromNodes_Union 多节点重置的并集去重验证：
// 菱形 A → B,C → D；批量重置 B,C 时，D 是 B 和 C 的共同下游，
// 应只被重置一次（并集去重），且 A 保持 SUCCESS 不被重置。
func TestRuntimeImpl_ResetFromNodes_Union(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	rt := loadInto(t, ctx, "reset-nodes-union", fmt.Sprintf(`
Version: "1.0"
Name: reset-nodes-union
Executors:
  local:
    type: local
Graph: |
  stateDiagram-v2
    [*] --> A
    A --> B
    A --> C
    B --> D
    C --> D
    D --> [*]
Nodes:
  A:
    name: A
    executor: local
    steps:
      - name: step1
        run: echo a >> %s
  B:
    name: B
    executor: local
    steps:
      - name: step1
        run: echo b >> %s
  C:
    name: C
    executor: local
    steps:
      - name: step1
        run: echo c >> %s
  D:
    name: D
    executor: local
    steps:
      - name: step1
        run: echo d >> %s
`, filepath.Join(dir, "a.log"), filepath.Join(dir, "b.log"), filepath.Join(dir, "c.log"), filepath.Join(dir, "d.log")))

	// 首轮全成功
	for _, id := range []string{"A", "B", "C", "D"} {
		if s := nodeStatus(t, rt, "reset-nodes-union", id); s != core.StatusSuccess {
			t.Fatalf("node %s should be SUCCESS after first run, got %q", id, s)
		}
	}

	// 批量重置 B,C（D 是共同下游，应只重置一次）
	reset, err := rt.ResetFromNodes(ctx, "reset-nodes-union", []string{"B", "C"})
	if err != nil {
		t.Fatalf("ResetFromNodes: %v", err)
	}
	sort.Strings(reset)
	expected := []string{"B", "C", "D"}
	if len(reset) != len(expected) {
		t.Fatalf("reset nodes = %v, want %v (D 应只出现一次，并集去重)", reset, expected)
	}
	for i, rid := range reset {
		if rid != expected[i] {
			t.Fatalf("reset[%d] = %s, want %s", i, rid, expected[i])
		}
	}

	// 验证 A 未重置、B/C/D 重置
	if s := nodeStatus(t, rt, "reset-nodes-union", "A"); s != core.StatusSuccess {
		t.Fatalf("upstream A should stay SUCCESS, got %q", s)
	}
	for _, id := range []string{"B", "C", "D"} {
		if s := nodeStatus(t, rt, "reset-nodes-union", id); s != "" {
			t.Fatalf("node %s should be reset (empty status), got %q", id, s)
		}
	}
}

// TestRuntimeImpl_ResetFromNodes_Overlap 交叉下游去重：重置 TrLoad,GenCard
// （GenCard 是 TrLoad 的下游），GenCard 应只重置一次。
func TestRuntimeImpl_ResetFromNodes_Overlap(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	rt := loadInto(t, ctx, "reset-nodes-overlap", fmt.Sprintf(`
Version: "1.0"
Name: reset-nodes-overlap
Executors:
  local:
    type: local
Graph: |
  stateDiagram-v2
    [*] --> TrLoad
    [*] --> TeLoad
    TrLoad --> Pipe
    TeLoad --> Pipe
    Pipe --> GenCard
    Pipe --> GenScene
    GenCard --> [*]
    GenScene --> [*]
Nodes:
  TrLoad:
    name: TrLoad
    executor: local
    steps:
      - name: step1
        run: echo tr >> %s
  TeLoad:
    name: TeLoad
    executor: local
    steps:
      - name: step1
        run: echo te >> %s
  Pipe:
    name: Pipe
    executor: local
    steps:
      - name: step1
        run: echo pipe >> %s
  GenCard:
    name: GenCard
    executor: local
    steps:
      - name: step1
        run: echo card >> %s
  GenScene:
    name: GenScene
    executor: local
    steps:
      - name: step1
        run: echo scene >> %s
`, filepath.Join(dir, "tr.log"), filepath.Join(dir, "te.log"), filepath.Join(dir, "pipe.log"), filepath.Join(dir, "card.log"), filepath.Join(dir, "scene.log")))

	// 首轮全成功
	for _, id := range []string{"TrLoad", "TeLoad", "Pipe", "GenCard", "GenScene"} {
		if s := nodeStatus(t, rt, "reset-nodes-overlap", id); s != core.StatusSuccess {
			t.Fatalf("node %s should be SUCCESS after first run, got %q", id, s)
		}
	}

	// 批量重置 TrLoad,GenCard：GenCard 是 TrLoad 的下游（经 Pipe），
	// 应只重置一次；Pipe 也是 TrLoad 下游，只重置一次。
	reset, err := rt.ResetFromNodes(ctx, "reset-nodes-overlap", []string{"TrLoad", "GenCard"})
	if err != nil {
		t.Fatalf("ResetFromNodes: %v", err)
	}
	// GenCard 在 TrLoad 下游（经 Pipe），且自身在列表里——只算一次
	count := make(map[string]int)
	for _, rid := range reset {
		count[rid]++
	}
	for rid, n := range count {
		if n > 1 {
			t.Errorf("node %s reset %d times, want 1 (union dedup)", rid, n)
		}
	}
	// 期望重置集合：TrLoad, Pipe, GenCard, GenScene（TeLoad 不在 TrLoad 下游，不重置）
	sort.Strings(reset)
	expected := []string{"GenCard", "GenScene", "Pipe", "TrLoad"}
	if len(reset) != len(expected) {
		t.Fatalf("reset = %v, want %v", reset, expected)
	}
}
