package flowx

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/LerkoX/flowx/core"
	"github.com/LerkoX/flowx/dag"
	"github.com/LerkoX/flowx/executor/provider"
	"github.com/LerkoX/flowx/template"
	"github.com/tetrafolium/mermaid-check/ast"
	"github.com/tetrafolium/mermaid-check/parser"
)

// buildGraph 构建图结构
func (r *RuntimeImpl) buildGraph(config *core.WorkflowConfig) dag.Graph {
	graph := dag.NewDGAGraph()

	// 创建节点
	nodeMap := make(map[string]dag.Node)
	for nodeName, nodeConfig := range config.Nodes {
		// nodeConfig 是结构体副本，但 Steps 切片与 config.Nodes 共享底层数组，
		// 先深拷贝再分配 ID，避免污染存储的配置（否则 UpdateConfig 比对时
		// 旧配置步骤已带运行时 ID，与新解析的配置不相等，误判为节点被修改）
		stepsCopy := make([]core.Step, len(nodeConfig.Steps))
		copy(stepsCopy, nodeConfig.Steps)
		nodeConfig.Steps = stepsCopy

		// 初始状态：如果有 runtime 则用 runtime 的 status，否则用 core.StatusUnknown
		initialStatus := core.StatusUnknown
		if nodeConfig.Runtime != nil && nodeConfig.Runtime.Status != "" {
			initialStatus = nodeConfig.Runtime.Status
		}

		// 确保步骤有ID
		for i := range nodeConfig.Steps {
			if nodeConfig.Steps[i].Id == "" {
				nodeConfig.Steps[i].Id = core.NewUUID()
			}
		}

		// 构建节点配置，包含 extract 配置
		nodeConfigMap := make(map[string]any)
		for k, v := range nodeConfig.Config {
			nodeConfigMap[k] = v
		}
		// 将 extract 配置添加到 config 中
		if nodeConfig.Extract != nil {
			nodeConfigMap["extract"] = nodeConfig.Extract
		}

		node := dag.NewDGANodeWithConfig(
			nodeName,
			initialStatus,
			nodeConfig.Executor,
			nodeConfig.Image,
			nodeConfig.Steps,
			nodeConfigMap,
		)

		// 恢复运行时状态
		if nodeConfig.Runtime != nil {
			node.SetRuntimeStatus(nodeConfig.Runtime)
		}

		// 确保节点有ID
		node.EnsureIds()

		nodeMap[nodeName] = node
		graph.AddVertex(node)
	}

	// 解析图关系并添加边
	if config.Graph != "" {
		r.parseGraphEdges(graph, nodeMap, config.Graph)
	}

	return graph
}

// SetWorkflowParam 设置 workflow 的 param 值（内部使用）
func SetWorkflowParam(workflow dag.Workflow, param map[string]interface{}) {
	if workflowImpl, ok := workflow.(*dag.WorkflowImpl); ok {
		workflowImpl.SetParam(param)
	}
}

// parseGraphEdges 解析图边关系
// 按首行图头分派：stateDiagram(-v2) 走状态图解析；flowchart/graph 走流程图解析
// （支持 subgraph 分组，分组仅作视觉归属，内部边递归拍平为普通边）
func (r *RuntimeImpl) parseGraphEdges(graph dag.Graph, nodeMap map[string]dag.Node, graphStr string) {
	firstLine, _, _ := strings.Cut(strings.TrimSpace(graphStr), "\n")
	firstLine = strings.TrimSpace(firstLine)
	if firstLine == "graph" || strings.HasPrefix(firstLine, "graph ") ||
		firstLine == "flowchart" || strings.HasPrefix(firstLine, "flowchart ") {
		r.parseFlowchartEdges(graph, nodeMap, graphStr)
		return
	}
	r.parseStateDiagramEdges(graph, nodeMap, graphStr)
}

// parseStateDiagramEdges 解析 stateDiagram-v2 图边关系
// 使用 mermaid-check 库解析 stateDiagram-v2 语法
// 支持从边标签中解析条件表达式，例如：A --> B: label[{eq .Param}]
func (r *RuntimeImpl) parseStateDiagramEdges(graph dag.Graph, nodeMap map[string]dag.Node, graphStr string) {
	stateParser := parser.NewStateParser()
	diagram, err := stateParser.Parse(graphStr)
	if err != nil {
		// 解析失败时静默返回，不建立边关系
		return
	}

	// 转换为状态图
	stateDiagram, ok := diagram.(*ast.StateDiagram)
	if !ok {
		return
	}

	// 获取 dag.DGAGraph 用于记录入口/出口节点
	dgaGraph, isDGA := graph.(*dag.DGAGraph)

	// 遍历所有语句，提取转换关系
	for _, stmt := range stateDiagram.Statements {
		// 尝试转换为 Transition
		if transition, ok := stmt.(*ast.Transition); ok {
			// 记录入口节点（[*] --> X）
			if transition.From == "[*]" {
				if isDGA && transition.To != "[*]" {
					dgaGraph.AddEntryNode(transition.To)
				}
				continue
			}
			// 记录出口节点（X --> [*]）
			if transition.To == "[*]" {
				if isDGA {
					dgaGraph.AddExitNode(transition.From)
				}
				continue
			}

			srcNode, srcExists := nodeMap[transition.From]
			destNode, destExists := nodeMap[transition.To]

			if !srcExists || !destExists {
				continue
			}

			// 从 Label 中提取条件表达式
			expression := r.extractExpression(transition.Label)

			// 添加边关系（有条件表达式则创建条件边）
			var edge dag.Edge
			if expression != "" {
				edge = dag.NewConditionalEdge(srcNode, destNode, expression)
			} else {
				edge = dag.NewDGAEdge(srcNode, destNode)
			}
			_ = graph.AddEdge(edge)
		}
	}
}

// flowchartStarToken flowchart 语法没有 [*] 起止伪状态，且 mermaid-check 的
// flowchart 解析器只接受 \w+ 节点 ID；解析前把 [*] 替换为合法标识符占位
const flowchartStarToken = "FLOWX_STAR"

// parseFlowchartEdges 解析 flowchart/graph 图边关系
// 边标签语法：A -->|{{expr}}| B（等价 stateDiagram 的 A --> B: {{expr}}）
// 起止伪状态沿用 [*] 写法：[*] --> A 标记入口，A --> [*] 标记出口
func (r *RuntimeImpl) parseFlowchartEdges(graph dag.Graph, nodeMap map[string]dag.Node, graphStr string) {
	flowParser := parser.NewFlowchartParser()
	diagram, err := flowParser.Parse(strings.ReplaceAll(graphStr, "[*]", flowchartStarToken))
	if err != nil {
		// 解析失败时静默返回，不建立边关系（与 stateDiagram 路径一致）
		return
	}
	flowchart, ok := diagram.(*ast.Flowchart)
	if !ok {
		return
	}
	dgaGraph, isDGA := graph.(*dag.DGAGraph)
	r.walkFlowchartStatements(flowchart.Statements, graph, nodeMap, dgaGraph, isDGA)
}

// walkFlowchartStatements 遍历 flowchart 语句提取边；subgraph 递归展开
func (r *RuntimeImpl) walkFlowchartStatements(stmts []ast.Statement, graph dag.Graph, nodeMap map[string]dag.Node, dgaGraph *dag.DGAGraph, isDGA bool) {
	for _, stmt := range stmts {
		switch s := stmt.(type) {
		case *ast.Subgraph:
			// 分组仅作视觉归属，内部边递归拍平为普通边
			r.walkFlowchartStatements(s.Statements, graph, nodeMap, dgaGraph, isDGA)
		case *ast.Link:
			from, to := s.From, s.To
			if from == flowchartStarToken {
				from = "[*]"
			}
			if to == flowchartStarToken {
				to = "[*]"
			}
			// 记录入口节点（[*] --> X）
			if from == "[*]" {
				if isDGA && to != "[*]" {
					dgaGraph.AddEntryNode(to)
				}
				continue
			}
			// 记录出口节点（X --> [*]）
			if to == "[*]" {
				if isDGA {
					dgaGraph.AddExitNode(from)
				}
				continue
			}

			srcNode, srcExists := nodeMap[from]
			destNode, destExists := nodeMap[to]
			if !srcExists || !destExists {
				continue
			}

			expression := r.extractExpression(s.Label)
			var edge dag.Edge
			if expression != "" {
				edge = dag.NewConditionalEdge(srcNode, destNode, expression)
			} else {
				edge = dag.NewDGAEdge(srcNode, destNode)
			}
			_ = graph.AddEdge(edge)
		}
	}
}

// ExtractExpression 从边标签中提取条件表达式（公共函数供测试使用）
// 使用模板引擎的 Validate 方法验证表达式语法
// 先检查是否包含模板标记 {{ 或 {%，再使用模板引擎验证
func ExtractExpression(label string) string {
	if label == "" {
		return ""
	}

	// 检查是否包含模板表达式标记 {{ 或 {%
	if !strings.Contains(label, "{{") && !strings.Contains(label, "{%") {
		return ""
	}

	// 使用模板引擎验证表达式语法
	engine := template.NewPongo2TemplateEngine()
	if err := engine.Validate(label); err == nil {
		return label
	}
	return ""
}

// extractExpression 从边标签中提取条件表达式（内部使用）
// 使用模板引擎的Validate方法验证label是否是有效的模板表达式
func (r *RuntimeImpl) extractExpression(label string) string {
	if label == "" {
		return ""
	}

	// 检查是否包含模板表达式标记 {{ 或 {%
	if !strings.Contains(label, "{{") && !strings.Contains(label, "{%") {
		return ""
	}

	// 不能用 r.getTemplateEngine()：buildGraph 可能在持有 r.mu 写锁的
	// prepareWorkflow 中被调用，内部再 RLock 会自死锁；
	// ModifyGraph 路径持读锁时若有写者等待也会死锁。
	// Validate 是无状态语法校验，与包级 ExtractExpression 一致，直接新建引擎。
	engine := template.NewPongo2TemplateEngine()

	// 使用模板引擎验证label是否是有效的模板表达式
	if err := engine.Validate(label); err == nil {
		return label
	}
	return ""
}

// ModifyGraph 对暂停或停止的流水线执行图修改（原子操作）
func (r *RuntimeImpl) ModifyGraph(ctx context.Context, id string, modifications dag.GraphModifications) error {
	r.mu.RLock()
	workflow, exists := r.workflows[id]
	config, configExists := r.workflowConfigs[id]
	r.mu.RUnlock()

	if !exists {
		return fmt.Errorf("workflow with id %s not found", id)
	}

	// 校验可修改状态
	if !workflow.IsModifiable() {
		return core.ErrWorkflowRunning
	}

	graph := workflow.GetGraph()

	// 快照当前状态用于回滚
	snapshotNodes := graph.Nodes()
	snapshotEdges := graph.Edges()

	// 节点替换（同时在 RemoveNodes 与 AddNodes 中）会连带删除其关联边；
	// 仅改节点配置（如 executor）而 Graph 未变时不会重加边，需记录下来在
	// 重加节点后恢复，否则被替换节点会变成孤立节点、调度顺序丢失
	type edgeSnapshot struct {
		source, target, expression string
	}
	addNodeIDs := make(map[string]bool)
	for _, nodeConfig := range modifications.AddNodes {
		nodeName := nodeConfig.Id
		if nodeName == "" {
			nodeName = nodeConfig.Name
		}
		addNodeIDs[nodeName] = true
	}
	replacedIDs := make(map[string]bool)
	for _, nodeID := range modifications.RemoveNodes {
		if addNodeIDs[nodeID] {
			replacedIDs[nodeID] = true
		}
	}
	// 被「纯删除」（RemoveNodes 但不在 AddNodes）的节点：其关联边随之消亡，
	// 不再恢复——否则无法删除一个仍被已替换节点边引用的失败节点
	// （只能改成透传节点曲线救国的教训）
	deletedIDs := make(map[string]bool)
	for _, nodeID := range modifications.RemoveNodes {
		if !addNodeIDs[nodeID] {
			deletedIDs[nodeID] = true
		}
	}
	var replacedEdges []edgeSnapshot
	if len(replacedIDs) > 0 {
		for _, edge := range graph.Edges() {
			sid, tid := edge.Source().Id(), edge.Target().Id()
			if deletedIDs[sid] || deletedIDs[tid] {
				continue
			}
			if replacedIDs[sid] || replacedIDs[tid] {
				replacedEdges = append(replacedEdges, edgeSnapshot{sid, tid, edge.Expression()})
			}
		}
	}

	// 回滚函数
	rollback := func() {
		// 恢复被删除的节点
		for _, node := range snapshotNodes {
			if _, ok := graph.GetNode(node.Id()); !ok {
				graph.AddVertex(node)
			}
		}
		// 恢复被删除的边
		for _, edge := range snapshotEdges {
			if _, ok := graph.GetEdge(edge.Source().Id(), edge.Target().Id()); !ok {
				_ = graph.AddEdge(edge)
			}
		}
	}

	// 1. 先删除边（在删除节点之前，避免悬空引用）
	for _, removal := range modifications.RemoveEdges {
		if err := graph.RemoveEdge(removal.Source, removal.Target); err != nil {
			rollback()
			return fmt.Errorf("failed to remove edge %s->%s: %w", removal.Source, removal.Target, err)
		}
	}

	// 2. 删除节点（自动删除关联边）
	for _, nodeID := range modifications.RemoveNodes {
		if err := graph.RemoveVertex(nodeID); err != nil {
			rollback()
			return fmt.Errorf("failed to remove node %s: %w", nodeID, err)
		}
	}

	// 3. 添加新节点
	nodeMap := make(map[string]dag.Node)
	for _, nodeConfig := range modifications.AddNodes {
		// 确保步骤有 ID
		for i := range nodeConfig.Steps {
			if nodeConfig.Steps[i].Id == "" {
				nodeConfig.Steps[i].Id = core.NewUUID()
			}
		}

		nodeConfigMap := make(map[string]any)
		for k, v := range nodeConfig.Config {
			nodeConfigMap[k] = v
		}
		if nodeConfig.Extract != nil {
			nodeConfigMap["extract"] = nodeConfig.Extract
		}

		// 节点 ID 优先使用 Id（computeNodeModifications 已填入 Nodes map key，
		// 与 buildGraph 使用 map key 的语义一致）；Name 为显示名，仅作回退
		nodeName := nodeConfig.Id
		if nodeName == "" {
			nodeName = nodeConfig.Name
		}

		node := dag.NewDGANodeWithConfig(
			nodeName,
			core.StatusUnknown,
			nodeConfig.Executor,
			nodeConfig.Image,
			nodeConfig.Steps,
			nodeConfigMap,
		)
		node.EnsureIds()
		nodeMap[nodeName] = node
		graph.AddVertex(node)
	}

	// 3.5 恢复被替换节点的关联边（用重加后的新节点对象重建；AddGraph/AddEdges
	// 可能已覆盖部分边，已存在的跳过）
	for _, es := range replacedEdges {
		if _, ok := graph.GetEdge(es.source, es.target); ok {
			continue
		}
		srcNode, ok := graph.GetNode(es.source)
		if !ok {
			rollback()
			return fmt.Errorf("source node %s not found for preserved edge", es.source)
		}
		destNode, ok := graph.GetNode(es.target)
		if !ok {
			rollback()
			return fmt.Errorf("target node %s not found for preserved edge", es.target)
		}
		var edge dag.Edge
		if es.expression != "" {
			edge = dag.NewConditionalEdge(srcNode, destNode, es.expression)
		} else {
			edge = dag.NewDGAEdge(srcNode, destNode)
		}
		if err := graph.AddEdge(edge); err != nil {
			rollback()
			return fmt.Errorf("failed to preserve edge %s->%s: %w", es.source, es.target, err)
		}
	}

	// 4. 添加新边
	for _, edgeMod := range modifications.AddEdges {
		srcNode, ok := graph.GetNode(edgeMod.Source)
		if !ok {
			rollback()
			return fmt.Errorf("source node %s not found for edge", edgeMod.Source)
		}
		destNode, ok := graph.GetNode(edgeMod.Target)
		if !ok {
			rollback()
			return fmt.Errorf("target node %s not found for edge", edgeMod.Target)
		}

		var edge dag.Edge
		if edgeMod.Expression != "" {
			edge = dag.NewConditionalEdge(srcNode, destNode, edgeMod.Expression)
		} else {
			edge = dag.NewDGAEdge(srcNode, destNode)
		}

		if err := graph.AddEdge(edge); err != nil {
			rollback()
			return fmt.Errorf("failed to add edge %s->%s: %w", edgeMod.Source, edgeMod.Target, err)
		}
	}

	// 5. 解析 Mermaid 图片段
	if modifications.AddGraph != "" {
		// 合并已有的和新创建的 nodeMap
		existingNodes := graph.Nodes()
		for k, v := range existingNodes {
			nodeMap[k] = v
		}
		r.parseGraphEdges(graph, nodeMap, modifications.AddGraph)
	}

	// 6. 校验图结构：允许条件回边（循环图），拒绝无条件环
	if graph.HasCycle() {
		if dga, ok := graph.(*dag.DGAGraph); ok && dga.IsCyclic() {
			// 条件回边产生的环，允许
		} else {
			rollback()
			return core.ErrHasCycle
		}
	}

	// 7. 更新存储的配置（保证 ExportConfig 准确）
	if configExists {
		// 更新 Nodes 配置
		if config.Nodes == nil {
			config.Nodes = make(map[string]core.NodeConfig)
		}
		for _, nodeID := range modifications.RemoveNodes {
			delete(config.Nodes, nodeID)
		}
		for _, nodeConfig := range modifications.AddNodes {
			nodeName := nodeConfig.Id
			if nodeName == "" {
				nodeName = nodeConfig.Name
			}
			config.Nodes[nodeName] = nodeConfig
		}
	}

	// 8. 触发图修改事件
	if workflowImpl, ok := workflow.(*dag.WorkflowImpl); ok {
		workflowImpl.NotifyEvent(dag.WorkflowGraphModified)
	}

	return nil
}

// UpdateConfig 通过新的 YAML 配置自动比对差异并更新流水线图
// 已执行的节点不允许删除或替换，只允许修改尚未运行的节点
// 除 Nodes 和 dag.Graph 外的其他配置字段不可更新
func (r *RuntimeImpl) UpdateConfig(ctx context.Context, id string, newConfigYAML string) error {
	r.mu.RLock()
	workflow, exists := r.workflows[id]
	oldConfig, configExists := r.workflowConfigs[id]
	r.mu.RUnlock()

	if !exists {
		return fmt.Errorf("workflow with id %s not found", id)
	}

	if !workflow.IsModifiable() {
		return core.ErrWorkflowRunning
	}

	newConfig, err := r.parseConfig(newConfigYAML)
	if err != nil {
		return fmt.Errorf("failed to parse new config: %w", err)
	}

	if configExists {
		if err := validateImmutableFields(oldConfig, newConfig); err != nil {
			return err
		}
	}

	graph := workflow.GetGraph()
	mods, err := r.computeNodeModifications(oldConfig, newConfig, graph)
	if err != nil {
		return err
	}

	if newConfig.Graph != oldConfig.Graph {
		edges := graph.Edges()
		for _, edge := range edges {
			mods.RemoveEdges = append(mods.RemoveEdges, dag.EdgeRemoval{
				Source: edge.Source().Id(),
				Target: edge.Target().Id(),
			})
		}
		if newConfig.Graph != "" {
			mods.AddGraph = newConfig.Graph
		}
	}

	// 配置增量（Param / Executors / Graph 字段）先应用并持久化：
	// 这三项可以不伴随任何节点/边变更（如只改 Param 或只增删执行器条目），
	// 若放在 mods.IsEmpty() 早退之后会被静默丢弃（exec 1126 实测：
	// 只加一个无引用执行器再导出快照，条目消失）。
	if err := r.applyConfigDelta(id, workflow, newConfig); err != nil {
		return err
	}

	// 节点显示名（Name）单独合并：nodeConfigEqual 明确忽略 Name（不影响执行语义），
	// 因此改名不会进修改集，也不会触发「已执行节点不可改」；不在这里落库的话，
	// 续跑快照里改的标题会被静默丢弃——导出快照仍回旧名（2026-12-01 exec 2151 实测）。
	// 已执行节点同样允许改名：它只影响画布/快照展示，不改变执行结果。
	applyNodeDisplayNames(r, id, newConfig)

	if mods.IsEmpty() {
		return nil
	}

	if err := r.ModifyGraph(ctx, id, mods); err != nil {
		return err
	}

	return nil
}

// applyConfigDelta 将新配置中的 Param / Executors / Graph 字段合并进运行中
// workflow 并同步到运行对象（SetParam / SetExecutorProvider）。与节点和边解耦，
// 因此在一份「仅改参数」的续跑快照上也会生效。
func (r *RuntimeImpl) applyConfigDelta(id string, workflow dag.Workflow,
	newConfig *core.WorkflowConfig) error {
	r.mu.Lock()
	config, ok := r.workflowConfigs[id]
	if !ok {
		r.mu.Unlock()
		return nil
	}
	config.Graph = newConfig.Graph
	// Param 允许更新（validateImmutableFields 已放行）：持久化新值，
	// 未运行节点的 {{ Param.x }} 模板按新值解析
	config.Param = newConfig.Param
	// 执行器条目合并：新增项补上、无引用删除项剔除
	//（validateExecutorsAdditive 已保证已有条目未被修改、被引用的未被删除）
	for name := range config.Executors {
		if _, ok := newConfig.Executors[name]; !ok {
			delete(config.Executors, name)
		}
	}
	// 持久化新增执行器条目（validateExecutorsAdditive 已保证已有条目未改删），
	// 否则 ExportExecutionConfig 导出的快照丢失新增条目
	if len(newConfig.Executors) > 0 {
		if config.Executors == nil {
			config.Executors = make(map[string]core.ExecutorConfig)
		}
		for name, execConfig := range newConfig.Executors {
			if _, exists := config.Executors[name]; !exists {
				config.Executors[name] = execConfig
			}
		}
	}
	paramNow := config.Param
	execsNow := make(map[string]core.ExecutorConfig, len(config.Executors))
	for k, v := range config.Executors {
		execsNow[k] = v
	}
	r.mu.Unlock()

	// Param 同步到运行中 workflow：节点模板（env/params/run）在**执行时**才
	// 渲染，只改 config.Param 不同步会让未运行节点仍按旧值解析
	// （exec 1125 实测：改 Param.mode=updated 后节点仍输出 initial）。
	// 已终结节点不会重跑，不受影响。
	if len(paramNow) > 0 {
		if wf, ok := workflow.(*dag.WorkflowImpl); ok {
			wf.SetParam(paramNow)
		}
	}

	// 将合并后的执行器集合重新注册到运行中 workflow 的 provider：
	// UpdateConfig 允许新增执行器条目（续跑追加异构节点，如 docker），
	// 但 provider 是 LoadWorkflow 时按旧配置构建的，不重建会导致新节点
	// 运行时报 executor config not found；删除无引用条目时同样需要重建
	// 才能让 provider 与快照一致。
	if len(execsNow) > 0 {
		execProvider := provider.NewProvider()
		for name, execConfig := range execsNow {
			execProvider.RegisterExecutor(name, provider.ExecutorConfig{
				Type:   execConfig.Type,
				Config: execConfig.Config,
			})
		}
		workflow.SetExecutorProvider(execProvider)
	}

	return nil
}

// validateImmutableFields 校验不可变字段是否被修改
func validateImmutableFields(old, new *core.WorkflowConfig) error {
	if old.Version != new.Version {
		return fmt.Errorf("%w: Version cannot be updated", core.ErrImmutableField)
	}
	if old.Name != new.Name {
		return fmt.Errorf("%w: Name cannot be updated", core.ErrImmutableField)
	}
	if old.MaxLoopIterations != new.MaxLoopIterations {
		return fmt.Errorf("%w: MaxLoopIterations cannot be updated", core.ErrImmutableField)
	}
	// Param 允许更新：快照是独立执行个体，Param 模板在未运行节点的 env/params
	// 里是惰性解析的（成功节点早已按旧值终结，不受影响）。典型场景：切换
	// service_url/service_token 后续跑剩余节点，不必整炉重跑。
	if err := validateExecutorsAdditive(old.Executors, new.Executors, new.Nodes); err != nil {
		return err
	}
	oldLog, newLog := old.Logging, new.Logging
	if len(oldLog.Headers) == 0 {
		oldLog.Headers = nil
	}
	if len(newLog.Headers) == 0 {
		newLog.Headers = nil
	}
	if !reflect.DeepEqual(oldLog, newLog) {
		return fmt.Errorf("%w: Logging cannot be updated", core.ErrImmutableField)
	}
	oldAI, newAI := old.AI, new.AI
	if len(oldAI.Constraints) == 0 {
		oldAI.Constraints = nil
	}
	if len(newAI.Constraints) == 0 {
		newAI.Constraints = nil
	}
	if !reflect.DeepEqual(oldAI, newAI) {
		return fmt.Errorf("%w: AI cannot be updated", core.ErrImmutableField)
	}
	oldMeta, newMeta := old.Metadate, new.Metadate
	oldMeta.Data = emptyMapToNil(oldMeta.Data)
	newMeta.Data = emptyMapToNil(newMeta.Data)
	if !reflect.DeepEqual(oldMeta, newMeta) {
		return fmt.Errorf("%w: Metadate cannot be updated", core.ErrImmutableField)
	}
	return nil
}

// emptyMapToNil 将空 map 归一化为 nil（用于不可变字段的稳定比较）
func emptyMapToNil(m map[string]interface{}) map[string]interface{} {
	if len(m) == 0 {
		return nil
	}
	return m
}

// validateExecutorsAdditive 校验执行器变更：快照中已有的条目不可修改；
// 允许新增条目（续跑追加的节点可能引入快照之外类型的执行器，如 docker）；
// 允许删除**无任何节点引用**的条目（节点重写为编写态后，物化残留的
// docker 执行器条目不应堵死快照更新）
func validateExecutorsAdditive(old, new map[string]core.ExecutorConfig, nodes map[string]core.NodeConfig) error {
	normOld := normalizeExecutors(old)
	normNew := normalizeExecutors(new)
	for name, oldExec := range normOld {
		newExec, ok := normNew[name]
		if !ok {
			if executorReferenced(name, nodes) {
				return fmt.Errorf("%w: executor %q cannot be removed (still referenced by nodes)", core.ErrImmutableField, name)
			}
			continue
		}
		if !reflect.DeepEqual(oldExec, newExec) {
			return fmt.Errorf("%w: executor %q cannot be modified", core.ErrImmutableField, name)
		}
	}
	return nil
}

// executorReferenced 检查执行器名是否被任一节点引用：物化节点的节点级
// Executor 字段，或编写态节点 Config.executor（string 简写或 {type,ref} 对象）
func executorReferenced(name string, nodes map[string]core.NodeConfig) bool {
	for _, nc := range nodes {
		if nc.Executor == name {
			return true
		}
		if ex, ok := nc.Config["executor"]; ok {
			switch v := ex.(type) {
			case string:
				if v == name {
					return true
				}
			case map[string]any:
				if v["ref"] == name || v["type"] == name {
					return true
				}
			}
		}
	}
	return false
}

// normalizeExecutors 归一化 Executors 配置：空 map 为 nil、各 entry 的 Config 空 map 为 nil
func normalizeExecutors(m map[string]core.ExecutorConfig) map[string]core.ExecutorConfig {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]core.ExecutorConfig, len(m))
	for k, v := range m {
		v.Config = emptyMapToNil(v.Config)
		out[k] = v
	}
	return out
}

// computeNodeModifications 比对新旧节点配置，计算差异
func (r *RuntimeImpl) computeNodeModifications(oldConfig, newConfig *core.WorkflowConfig, graph dag.Graph) (dag.GraphModifications, error) {
	var mods dag.GraphModifications

	oldNodes := oldConfig.Nodes
	if oldNodes == nil {
		oldNodes = make(map[string]core.NodeConfig)
	}
	newNodes := newConfig.Nodes
	if newNodes == nil {
		newNodes = make(map[string]core.NodeConfig)
	}

	// 找被删除的节点（old 有，new 没有）
	for nodeName := range oldNodes {
		if _, exists := newNodes[nodeName]; !exists {
			node, ok := graph.GetNode(nodeName)
			if ok && isNodeExecuted(node) {
				return mods, fmt.Errorf("%w: cannot remove node %q (status: %s)",
					core.ErrNodeAlreadyExecuted, nodeName, node.GetRuntimeStatus().Status)
			}
			mods.RemoveNodes = append(mods.RemoveNodes, nodeName)
		}
	}

	// 找新增/修改的节点
	for nodeName, newNodeConfig := range newNodes {
		// 节点身份以 Nodes map key 为准（与 buildGraph 一致）：Name 是显示名，
		// nodeRef 展开后可能与 map key 不同（如 echo 包显示名「回声」），
		// 若用 Name 当 ID 会导致多个追加节点坍缩为同一节点
		newNodeConfig.Id = nodeName
		if newNodeConfig.Name == "" {
			newNodeConfig.Name = nodeName
		}
		oldNodeConfig, exists := oldNodes[nodeName]
		if !exists {
			mods.AddNodes = append(mods.AddNodes, newNodeConfig)
		} else {
			if !nodeConfigEqual(oldNodeConfig, newNodeConfig) {
				node, ok := graph.GetNode(nodeName)
				if ok && isNodeExecuted(node) {
					return mods, fmt.Errorf("%w: cannot modify node %q (status: %s)",
						core.ErrNodeAlreadyExecuted, nodeName, node.GetRuntimeStatus().Status)
				}
				mods.RemoveNodes = append(mods.RemoveNodes, nodeName)
				mods.AddNodes = append(mods.AddNodes, newNodeConfig)
			}
		}
	}

	return mods, nil
}

// applyNodeDisplayNames 把新配置里的节点显示名合并进运行中配置（就地修改）。
//
// Name 只用于画布/快照展示，不参与执行（nodeConfigEqual 忽略它），所以这里对
// 所有节点（含已执行节点）直接覆盖，不需要经过图修改流程。空名跳过，避免
// 「编写态没写 name」把已有标题清掉。
func applyNodeDisplayNames(r *RuntimeImpl, id string, newConfig *core.WorkflowConfig) {
	if newConfig == nil || len(newConfig.Nodes) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	config, ok := r.workflowConfigs[id]
	if !ok || config == nil || config.Nodes == nil {
		return
	}
	for nodeName, nodeCfg := range newConfig.Nodes {
		if strings.TrimSpace(nodeCfg.Name) == "" {
			continue
		}
		current, exists := config.Nodes[nodeName]
		if !exists || current.Name == nodeCfg.Name {
			continue
		}
		current.Name = nodeCfg.Name
		config.Nodes[nodeName] = current
	}
}

// nodeConfigEqual 比较两个 core.NodeConfig 是否相等（忽略 Runtime 字段）
func nodeConfigEqual(a, b core.NodeConfig) bool {
	aCopy := a
	bCopy := b
	// 忽略运行时状态
	aCopy.Runtime = nil
	bCopy.Runtime = nil
	// Config（env/params 等）规范化后比较：encoding/json 序列化 map 键有序，
	// 结果确定。原先整体忽略（注释称 DeepEqual 不稳定）导致改 env/params
	// 不产生修改集——continue --file 修失败节点参数静默无效（exec 498 调试链）
	if configCanonical(aCopy.Config) != configCanonical(bCopy.Config) {
		return false
	}
	aCopy.Config = nil
	bCopy.Config = nil
	// 忽略 Description、Id 和 Name（不影响执行，Name 从 map key 派生）
	aCopy.Description = ""
	bCopy.Description = ""
	aCopy.Id = ""
	bCopy.Id = ""
	aCopy.Name = ""
	bCopy.Name = ""
	// 忽略步骤 ID（运行时分配，非用户配置；buildGraph/ModifyGraph 会回填）
	aCopy.Steps = stripStepIDs(aCopy.Steps)
	bCopy.Steps = stripStepIDs(bCopy.Steps)
	return reflect.DeepEqual(aCopy, bCopy)
}

// configCanonical 把节点 Config map 规范化为确定性字符串（map 键有序 JSON）；
// 空/nil 归一化为空串，避免 nil 与空 map 误判差异
func configCanonical(c map[string]any) string {
	if len(c) == 0 {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return fmt.Sprintf("%#v", c)
	}
	return string(b)
}

// stripStepIDs 返回清空 Id 的步骤副本；空切片归一化为 nil 保证 DeepEqual 稳定
func stripStepIDs(steps []core.Step) []core.Step {
	if len(steps) == 0 {
		return nil
	}
	out := make([]core.Step, len(steps))
	copy(out, steps)
	for i := range out {
		out[i].Id = ""
	}
	return out
}

// isNodeExecuted 判断节点是否已经执行过
func isNodeExecuted(node dag.Node) bool {
	status := node.GetRuntimeStatus()
	if status == nil {
		return false
	}
	// 仅 SUCCESS/RUNNING 视为"已执行"（不可改删）；FAILED/CANCELLED 允许经
	// UpdateConfig 改参后在续跑中重跑——失败节点无有效产出，冻结修改等于
	// 永久冻死（既不能重跑也不能改参，exec 498 事故链的一环）
	switch status.Status {
	case core.StatusSuccess, core.StatusRunning:
		return true
	default:
		return false
	}
}