package flowx

import (
	"context"
	"fmt"

	"github.com/LerkoX/flowx/core"
)

// ResetFromNode 重置指定节点及其全部下游节点的运行时状态（含历史提取），
// 使它们回到未执行态：之后 UpdateConfig 允许修改这些节点、Rerun 会重跑它们；
// 上游节点保持 SUCCESS，输出继续复用（接口语义见 runtime.go）。
//
// 与 Rerun/UpdateConfig 同样要求流水线处于可修改（非运行中）状态；
// 被重置节点的后续重跑走 Rerun——其 step 级跳过逻辑只认 SUCCESS，
// 状态被清为 nil 的节点会完整重新执行。
func (r *RuntimeImpl) ResetFromNode(ctx context.Context, id string, nodeID string) ([]string, error) {
	r.mu.RLock()
	workflow, exists := r.workflows[id]
	r.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("workflow with id %s not found (not retained or already removed)", id)
	}
	if !workflow.IsModifiable() {
		return nil, core.ErrWorkflowRunning
	}
	return workflow.ResetFromNode(nodeID)
}
