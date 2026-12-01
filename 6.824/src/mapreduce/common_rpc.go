package mapreduce

import (
	"fmt"
	"net/rpc"
)

// 以下是RPC类型和方法。
// 字段名必须以大写字母开头,否则RPC会失效。

// DoTaskArgs保存了作业被调度到某个worker上时,传给它的参数。
// DoTaskArgs保存保护参数，用于为worker分配工作。
type DoTaskArgs struct {
	JobName    string   // 工作的名字
	File       string   // 待处理的文件名
	Phase      jobPhase // 工作类型是map还是reduce
	TaskNumber int      // 任务的索引？

	// NumOtherPhase是另一个阶段的总任务数; mapper需要这个数字
	// 来计算输出桶(中间文件)的数量, reducer需要它来知道要收集
	// 多少个输入文件。
	// 全部任务数量，mapper需要这个数字去计算输出的数量, 同时reducer需要知道有多少输入文件需要收集。
	NumOtherPhase int
}

// ShutdownReply是WorkerShutdown的回复。
// 它包含该worker从启动以来已经处理的任务数量。
// ShutdownReply是WorkerShutdown的回应,Ntasks表示worker从启动开始已经处理的任务。
type ShutdownReply struct {
	Ntasks int
}

// RegisterArgs是worker向master注册时传递的参数。
// worker注册到master的时候，传递的参数。
type RegisterArgs struct {
	Worker string
}

// call()向服务器srv上的rpcname处理函数发送一个RPC,
// 参数为args,等待回复,并把
// 回复留在reply中。reply参数应该是
// 一个回复结构的地址。
//
// 如果服务器作出了响应,call()返回true;如果
// call()无法联系到服务器,则返回false。特别地,
// reply的内容有且仅在call()返回true时才是有效的。
//
// 你应该假设call()在收不到服务器回复时
// 过一会儿就会超时并返回一个错误。
//
// 在master.go、mapreduce.go、
// 和worker.go中,请使用call()发送所有RPC。请不要修改这个函数。
//

// 本地的rpc调用，使用是unix套接字
func call(srv string, rpcname string,
	args interface{}, reply interface{}) bool {

	c, errx := rpc.Dial("unix", srv)
	if errx != nil {
		return false
	}
	defer c.Close()

	err := c.Call(rpcname, args, reply)
	if err == nil {
		return true
	}

	fmt.Println(err)
	return false
}
