package mapreduce

import "fmt"

// schedule启动并等待给定阶段(Map或Reduce)中的所有任务。
func (mr *Master) schedule(phase jobPhase) {
	var ntasks int
	var nios int // 输入(针对reduce)或输出(针对map)的数量
	switch phase {
	case mapPhase:
		ntasks = len(mr.files)
		nios = mr.nReduce
	case reducePhase:
		ntasks = mr.nReduce
		nios = len(mr.files)
	}

	fmt.Printf("Schedule: %v %v tasks (%d I/Os)\n", ntasks, phase, nios)

	// 所有ntasks个任务都必须被安排到worker上,而且只有当它们
	// 全部成功完成后这个函数才应该返回。
	// 记住worker可能会故障,而且任何一个给定的worker都可能完成
	// 多个任务。
	//
	// TODO:（在这里实现：把全部任务调度到 worker 上，并等待它们全部成功完成）
	//
	fmt.Printf("Schedule: %v phase done\n", phase)
}
