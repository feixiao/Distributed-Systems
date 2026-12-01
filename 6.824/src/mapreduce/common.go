package mapreduce

import (
	"fmt"
	"strconv"
)

// 是否开启调试?
const debugEnabled = false

// 只有当debugEnabled常量被设为true时,debug才会打印
func debug(format string, a ...interface{}) (n int, err error) {
	if debugEnabled {
		n, err = fmt.Printf(format, a...)
	}
	return
}

// jobPhase表示一个任务被安排为map任务还是reduce任务。
type jobPhase string

const (
	mapPhase    jobPhase = "Map"
	reducePhase          = "Reduce"
)

// KeyValue是一个用于保存传给map和
// reduce函数的键/值对的类型。
type KeyValue struct {
	Key   string
	Value string
}

// reduceName构造map任务<mapTask>为reduce任务<reduceTask>
// 产生的中间文件的文件名。
func reduceName(jobName string, mapTask int, reduceTask int) string {
	return "mrtmp." + jobName + "-" + strconv.Itoa(mapTask) + "-" + strconv.Itoa(reduceTask)
}

// mergeName构造reduce任务<reduceTask>的输出文件的文件名
func mergeName(jobName string, reduceTask int) string {
	return "mrtmp." + jobName + "-res-" + strconv.Itoa(reduceTask)
}
