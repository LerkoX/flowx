package dag

import (
	"context"

	"github.com/LerkoX/flowx/core"
	"github.com/LerkoX/flowx/executor"
	"github.com/LerkoX/flowx/logger"
	"github.com/LerkoX/flowx/metadata"
	"github.com/LerkoX/flowx/template"
)

var (
	//监听事件
	WorkflowInit                Event = core.EventWorkflowInit                // 流水线初始化
	WorkflowStart               Event = core.EventWorkflowStart               // 流水线开始执行
	WorkflowFinish              Event = core.EventWorkflowFinish              // 流水线完成
	WorkflowExecutorPrepare     Event = core.EventWorkflowExecutorPrepare     // 流水线执行器开始准备
	WorkflowExecutorPrepareDone Event = core.EventWorkflowExecutorPrepareDone // 流水线执行器准备完毕
	WorkflowNodeStart           Event = core.EventWorkflowNodeStart           // 节点开始
	WorkflowNodeFinish          Event = core.EventWorkflowNodeFinish          // 节点完成
	WorkflowNodeFailed          Event = core.EventWorkflowNodeFailed          // 节点执行失败
	WorkflowPaused              Event = core.EventWorkflowPaused              // 流水线暂停
	WorkflowResumed             Event = core.EventWorkflowResumed             // 流水线恢复
	WorkflowGraphModified       Event = core.EventWorkflowGraphModified       // 图被修改
)

type TraversalFn func(ctx context.Context, node Node) error

type Graph interface {
	GraphReader
	//AddVertex 添加顶点
	AddVertex(node Node)
	//AddEdge 添加边
	AddEdge(edge Edge) error
	//RemoveVertex 删除节点及其所有关联边
	RemoveVertex(nodeID string) error
	//RemoveEdge 删除指定的边
	RemoveEdge(srcID, destID string) error
	//HasCycle 检查图中是否存在环
	HasCycle() bool
}

type GraphReader interface {
	//Nodes
	Nodes() map[string]Node
	//Edges 返回所有的边
	Edges() []Edge
	//Traversal 遍历图结构
	Traversal(ctx context.Context, evalCtx EvaluationContext, fn TraversalFn) error
	//GetNode 根据节点ID查找节点
	GetNode(nodeID string) (Node, bool)
	//GetEdge 根据源节点和目标节点ID查找边
	GetEdge(srcID, destID string) (Edge, bool)
	//IncomingEdges 返回指向指定节点的所有边
	IncomingEdges(nodeID string) []Edge
	//OutgoingEdges 返回从指定节点出发的所有边
	OutgoingEdges(nodeID string) []Edge
}

// ExecutorProvider Executor提供者接口
// 从executor/core导入
type ExecutorProvider = executor.ExecutorProvider

// 流水线事件
type Event string

// 我们将整个流水线的运行过程中的事件抽象成对应的Event
// 这样我们就能再外部监听Event
type Listener interface {
	// 处理对应的事件将事件发生的对应的流水线和对应的事件作为参数传入
	Handle(p Workflow, event Event)
	// 获取当前注册的Event
	Events() []Event
}

// WorkflowListeningFn 流水线监听函数
type ListeningFn func(p Workflow)
type Metadata map[string]core.FieldItem

type Workflow interface {
	//ID 流水线的id
	Id() string
	//GetGraph 返回图结构
	GetGraph() Graph
	//SetGraph 设置图结构
	SetGraph(graph Graph)
	//Status 返回流水线的整体状态
	Status() string
	//SetMetadata 设置元数据
	SetMetadata(store metadata.MetadataStore)
	//Metadata 获取元数据
	Metadata() Metadata
	//Listening 流水线执行事件监听设置
	Listening(listener Listener)
	//Done流水线是否执行完成
	Done() <-chan struct{}
	//Run执行流水线
	Run(ctx context.Context) error
	//Notify 执行的步骤通知流水线
	Notify()
	//Cancel 取消流水线
	Cancel()
	//SetExecutorProvider 设置Executor提供者
	SetExecutorProvider(provider ExecutorProvider)
	//SetTemplateEngine 设置模板引擎
	SetTemplateEngine(engine template.TemplateEngine)
	//GetTemplateEngine 获取模板引擎
	GetTemplateEngine() template.TemplateEngine
	//SetPusher 设置日志推送器
	SetPusher(pusher logger.Pusher)
	//SetParam 设置参数
	SetParam(param map[string]interface{})
	//GetParam 获取参数
	GetParam() Metadata
	//Pause 暂停流水线，等待当前层执行完成后暂停
	Pause() error
	//Resume 恢复暂停的流水线
	Resume(ctx context.Context) error
	//IsModifiable 判断当前是否可修改图
	IsModifiable() bool
	//CurrentNode 返回当前正在执行的节点（如有）
	CurrentNode() Node
	// ResetFromNode 重置指定节点及其全部下游节点（沿正向边，不含循环回边方向）
	// 的运行时状态与历史提取（metadata），使它们回到未执行态：之后 UpdateConfig
	// 允许修改/替换这些节点（isNodeExecuted 视为未执行）、Rerun 会重新执行它们；
	// 上游节点保持 SUCCESS，其输出继续被复用——即「从指定节点开始重跑」。
	// 返回被重置的节点 ID 列表（BFS 序，含 nodeID 自身）。
	// 仅可在非 RUNNING 状态调用；节点不存在返回错误。
	ResetFromNode(nodeID string) ([]string, error)
}