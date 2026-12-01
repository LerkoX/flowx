package core

import "errors"

var (
	ErrInvalidGraph = errors.New("invalid graph")
	ErrHasCycle     = errors.New("has cycle")

	// 动态修改相关错误
	ErrWorkflowRunning    = errors.New("workflow is running, cannot modify")
	ErrNodeNotFound       = errors.New("node not found in graph")
	ErrEdgeNotFound       = errors.New("edge not found in graph")
	ErrNodeAlreadyRunning = errors.New("node is currently running, cannot remove")
	ErrInvalidState       = errors.New("invalid state for this operation")

	// 配置更新相关错误
	ErrImmutableField      = errors.New("immutable field cannot be updated")
	ErrNodeAlreadyExecuted = errors.New("node already executed, cannot remove or modify")

	// ErrNodeNoSteps 节点没有任何可执行步骤（steps 为空）。
	// 空 steps 的节点此前被当作 success 静默返回（只打一行控制台日志，
	// 不进执行日志、outputs 为 null），让「什么都没做」的节点看起来成功；
	// 现在统一按失败处理，调用方可 errors.Is(err, core.ErrNodeNoSteps) 判别。
	ErrNodeNoSteps = errors.New("no steps to execute")
)
