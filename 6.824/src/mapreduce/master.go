package mapreduce

import (
	"fmt"
	"net"
	"sync"
)

// Master保存master需要跟踪的全部状态。其中
// 特别重要的是registerChannel,它是通知
// master有worker已空闲、需要新工作的channel。
type Master struct {
	sync.Mutex

	address         string
	registerChannel chan string	// 通知master那些worker处于空闲状态。
	doneChannel     chan bool
	workers         []string        // 由互斥锁保护,master下面含有的worker的名字

	// 每个任务的信息
	jobName string   // 当前正在执行的作业的名字
	files   []string // 输入文件
	nReduce int      // reduce分区(任务)的数量

	shutdown chan struct{}
	l        net.Listener
	stats    []int
}

// Register是一个在worker启动之后由它们调用的RPC方法,
// 用来报告它们已经准备好接收任务。
// 一个供worker调用的rpc方法, 告诉master它们已经准备好接受任务。
func (mr *Master) Register(args *RegisterArgs, _ *struct{}) error {
	mr.Lock()
	defer mr.Unlock()
	debug("Register: worker %s\n", args.Worker)
	mr.workers = append(mr.workers, args.Worker)
	go func() {
		mr.registerChannel <- args.Worker // 通知master那些worker处于空闲状态。
	}()
	return nil
}

// newMaster初始化一个新的Map/Reduce Master
// 创建初始化master
func newMaster(master string) (mr *Master) {
	mr = new(Master)
	mr.address = master
	mr.shutdown = make(chan struct{})
	mr.registerChannel = make(chan string)
	mr.doneChannel = make(chan bool)
	return
}

// Sequential顺序地执行map和reduce任务,在安排下一个任务之前
// 等待每个任务完成。
// Sequential方法顺序的执行map和reduce任务,在分配下一个任务前需要前面的任务完成。
func Sequential(jobName string, files []string, nreduce int,
	mapF func(string, string) []KeyValue,
	reduceF func(string, []string) string,
) (mr *Master) {
	mr = newMaster("master")
	// 两个匿名函数
	go mr.run(jobName, files, nreduce, func(phase jobPhase) {
		switch phase {
		case mapPhase:
			for i, f := range mr.files {
				doMap(mr.jobName, i, f, mr.nReduce, mapF)
			}
		case reducePhase:
			for i := 0; i < mr.nReduce; i++ {
				doReduce(mr.jobName, i, len(mr.files), reduceF)
			}
		}
	}, func() {
		mr.stats = []int{len(files) + nreduce}
	})
	return
}

// Distributed把map和reduce任务安排到通过RPC注册到master的worker上。
// 将map和reduc任务分布到通过rpc注册到master的worker。
func Distributed(jobName string, files []string, nreduce int, master string) (mr *Master) {
	mr = newMaster(master)
	mr.startRPCServer()
	go mr.run(jobName, files, nreduce, mr.schedule, func() {
		mr.stats = mr.killWorkers()
		mr.stopRPCServer()
	})
	return
}

// run在给定数量的mapper和reducer上执行一个mapreduce作业。
//
// 首先,它把输入文件分配给给定数量的mapper,然后
// 在每个任务变得可用时把它安排到worker上。每个map任务把它的输出
// 放到若干"箱子"中,箱子的数量等于给定的reduce任务数量。
// 一旦所有mapper完成,worker开始被分配reduce任务。
//
// 当所有任务都完成时,reducer的输出被合并,
// 统计信息被收集,然后master被关闭。
//
// 注意这个实现假设有一个共享的文件系统。

// 在指定的mapper和reducer数量上面执行mapreduce工作.
// 首先,在指定数量的mapper上面分配输入文件，然后分配每个任务到可用的worker。每个map任务将它的输出
// 放置在一些“箱子”, 数量等于给定的reduce任务的数量。一旦全部的mapper工作完成，worker开始安排reduce任务。
//
// 当全部的任务完成的时候,reducer的输出被合并,统计被收集，然后master关闭退出。
//
// 注意：实现假设在一个共享的文件系统之上。
func (mr *Master) run(jobName string, files []string, nreduce int,
	schedule func(phase jobPhase),
	finish func(),
) {
	mr.jobName = jobName  	// job的名字
	mr.files = files	// 输入的文件
	mr.nReduce = nreduce    // reduce任务的数量限制

	fmt.Printf("%s: Starting Map/Reduce task %s\n", mr.address, mr.jobName)

	// 这两个函数都需要外面传入
	schedule(mapPhase)	// 安排map任务  schedule即master.go 64行传入的函数
	schedule(reducePhase)	// 安排reduce任务
	finish()		// 任务完成

	mr.merge()              // 合并结果

	fmt.Printf("%s: Map/Reduce task completed\n", mr.address)

	mr.doneChannel <- true
}

// Wait阻塞,直到当前已安排的工作完成。
// 这在所有任务都已安排并执行完成、最终输出
// 已经计算出来、且所有worker都已关闭时发生。
func (mr *Master) Wait() {
	<-mr.doneChannel  // 等待run运行完成
}

// killWorkers通过给每个worker发送一个Shutdown RPC来清理所有worker。
// 它还收集并返回每个worker执行的任务数量。
func (mr *Master) killWorkers() []int {
	mr.Lock()
	defer mr.Unlock()
	ntasks := make([]int, 0, len(mr.workers))
	for _, w := range mr.workers {
		debug("Master: shutdown worker %s\n", w)
		var reply ShutdownReply
		ok := call(w, "Worker.Shutdown", new(struct{}), &reply)
		if ok == false {
			fmt.Printf("Master: RPC %s shutdown error\n", w)
		} else {
			ntasks = append(ntasks, reply.Ntasks)
		}
	}
	return ntasks
}
