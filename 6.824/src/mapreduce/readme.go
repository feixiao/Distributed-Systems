// mapreduce包提供了一个带有顺序实现的简单mapreduce库。应用程序通常应该
// 调用Distributed() [位于master.go] 来启动一个作业,但为了调试目的,
// 也可以改为调用Sequential() [同样位于master.go] 来获得顺序执行。
//
// mapreduce实现的流程如下:
//
//   1. 应用程序提供一组输入文件、一个map函数、一个
//      reduce函数,以及reduce任务的数量(nReduce)。
//   2. 用这些信息创建一个master。它启动一个RPC服务器(参见
//      master_rpc.go),并等待worker注册(使用RPC调用
//      Register() [定义在master.go中])。当任务变得可用时
//      (在第4步和第5步中),schedule() [schedule.go] 决定如何把这些任务
//      分配给worker,以及如何处理worker故障。
//   3. master把每个输入文件看作一个map任务,并且对每个任务至少
//      调用一次doMap() [common_map.go]。它要么直接调用(使用Sequential()时),
//      要么向worker发出DoJob RPC [worker.go]。每次doMap()调用都会
//      读取相应的文件,对该文件的内容调用map函数,并为每个map文件
//      产生nReduce个文件。因此,在所有map任务完成后,将有 #files x nReduce 个文件:
//
//          f0-0, ..., f0-0, f0-<nReduce-1>, ...,
//          f<#files-1>-0, ... f<#files-1>-<nReduce-1>.
//
//   4. 接下来master对每个reduce任务至少调用一次doReduce() [common_reduce.go]。
//      与doMap()一样,它要么直接调用,要么通过worker调用。doReduce()
//      收集来自每个map的nReduce个reduce文件 (f-*-<reduce>),并对这些文件
//      运行reduce函数。这将产生nReduce个结果文件。
//   5. master调用mr.merge() [master_splitmerge.go],把上一步产生的
//      所有nReduce个文件合并成单个输出。
//   6. master向它的每个worker发送一个Shutdown RPC,然后关闭它自己的
//      RPC服务器。
//
// TODO:
// 你自己需要编写/修改doMap、doReduce和schedule。它们分别位于
// common_map.go、common_reduce.go和schedule.go中。
// 另外你还需要在../main/wc.go中编写map和reduce函数。
//
// 你不需要修改其他任何文件,但阅读它们也许会有所帮助,
// 以便理解其他方法如何融入系统的整体架构。
package mapreduce
