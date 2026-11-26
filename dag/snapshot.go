package dag

import (
	"github.com/LerkoX/flowx/core"
	"gopkg.in/yaml.v2"
)

// Snapshotter 状态快照接口
type Snapshotter interface {
	// TakeSnapshot 从 Workflow 生成带状态的配置
	TakeSnapshot(workflow Workflow, originalConfig *core.WorkflowConfig) (*core.WorkflowConfig, error)
	// ToYAML 将配置转换为 YAML
	ToYAML(config *core.WorkflowConfig) (string, error)
}

// WorkflowSnapshotter 实现
type WorkflowSnapshotter struct{}

func NewWorkflowSnapshotter() *WorkflowSnapshotter {
	return &WorkflowSnapshotter{}
}

// TakeSnapshot 将当前状态序列化为 WorkflowConfig
func (ps *WorkflowSnapshotter) TakeSnapshot(workflow Workflow, originalConfig *core.WorkflowConfig) (*core.WorkflowConfig, error) {
	// 深拷贝原始配置
	configBytes, err := yaml.Marshal(originalConfig)
	if err != nil {
		return nil, err
	}

	var config core.WorkflowConfig
	if err := yaml.Unmarshal(configBytes, &config); err != nil {
		return nil, err
	}

	// 更新 Nodes 的 runtime 状态
	graph := workflow.GetGraph()
	for nodeName, node := range graph.Nodes() {
		if nodeConfig, exists := config.Nodes[nodeName]; exists {
			// 更新节点ID和运行时状态
			if rt := node.GetRuntimeStatus(); rt != nil {
				nodeConfig.Id = rt.Id
				// 创建 runtime 的深拷贝
				runtimeCopy := *rt
				// 深拷贝 Steps
				if len(rt.Steps) > 0 {
					runtimeCopy.Steps = make([]core.StepRuntimeStatus, len(rt.Steps))
					copy(runtimeCopy.Steps, rt.Steps)
				}
				// 深拷贝 Executor 信息
				if rt.Executor != nil {
					execCopy := *rt.Executor
					if len(rt.Executor.Info) > 0 {
						execCopy.Info = make(map[string]interface{})
						for k, v := range rt.Executor.Info {
							execCopy.Info[k] = v
						}
					}
					runtimeCopy.Executor = &execCopy
				}
				// 深拷贝 Custom 字段
				if len(rt.Custom) > 0 {
					runtimeCopy.Custom = make(map[string]interface{})
					for k, v := range rt.Custom {
						runtimeCopy.Custom[k] = v
					}
				}
				nodeConfig.Runtime = &runtimeCopy
			} else {
				// 节点运行时已被清空（如 ResetFromNode 重置）：快照同步清除——
				// 否则原配置里的旧终态残留进快照，下次 LoadWorkflow 后该节点
				// 仍被当作已执行（不能改参/不会被 Rerun 重跑，重置失效）。
				nodeConfig.Runtime = nil
			}
			// 更新步骤ID
			nodeSteps := node.GetSteps()
			for i := range nodeConfig.Steps {
				for _, step := range nodeSteps {
					if nodeConfig.Steps[i].Name == step.Name {
						nodeConfig.Steps[i].Id = step.Id
						break
					}
				}
			}
			config.Nodes[nodeName] = nodeConfig
		}
	}

	return &config, nil
}

// ToYAML 将配置转换为 YAML
func (ps *WorkflowSnapshotter) ToYAML(config *core.WorkflowConfig) (string, error) {
	data, err := yaml.Marshal(config)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
