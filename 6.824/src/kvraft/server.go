package raftkv

import (
	"encoding/gob"
	"labrpc"
	"log"
	"raft"
	"sync"
)

const Debug = 0

func DPrintf(format string, a ...interface{}) (n int, err error) {
	if Debug > 0 {
		log.Printf(format, a...)
	}
	return
}


type Op struct {
	// 你的定义放在这里。
	// 字段名必须以大写字母开头，
	// 否则 RPC 会出错。
}

type RaftKV struct {
	mu      sync.Mutex
	me      int
	rf      *raft.Raft
	applyCh chan raft.ApplyMsg

	maxraftstate int // 当日志增长到这么大时做快照

	// 你的定义放在这里。
}


func (kv *RaftKV) Get(args *GetArgs, reply *GetReply) {
	// 你的代码放在这里。
}

func (kv *RaftKV) PutAppend(args *PutAppendArgs, reply *PutAppendReply) {
	// 你的代码放在这里。
}

//
// 测试程序在某个 RaftKV 实例不再需要时会
// 调用 Kill()。你不需要在 Kill() 里做什么，
// 但做一些事情可能更方便一些（例如）
// 关闭这个实例的调试输出。
//
func (kv *RaftKV) Kill() {
	kv.rf.Kill()
	// 如果你愿意，也可以在这里添加代码。
}

//
// servers[] 包含一组将通过 Raft 协作、共同构成
// 容错 key/value 服务的服务器各自的地址。
// me 是当前服务器在 servers[] 中的下标。
// k/v 服务器应该用 persister.SaveSnapshot() 存储快照，
// Raft 应该用 persister.SaveRaftState() 保存
// 其状态（包括日志）。
// 当 Raft 保存的状态超过 maxraftstate 字节时，k/v 服务器应该做快照，
// 以便 Raft 能够对其日志做垃圾回收。
// 如果 maxraftstate 为 -1，则不需要做快照。
// StartKVServer() 必须快速返回，所以对于任何
// 需要长时间运行的工作，它应该启动 goroutine。
//
func StartKVServer(servers []*labrpc.ClientEnd, me int, persister *raft.Persister, maxraftstate int) *RaftKV {
	// 对你希望 Go 的 RPC 库能序列化/反序列化的
	// 结构体调用 gob.Register。
	gob.Register(Op{})

	kv := new(RaftKV)
	kv.me = me
	kv.maxraftstate = maxraftstate

	// 你的初始化代码放在这里。

	kv.applyCh = make(chan raft.ApplyMsg)
	kv.rf = raft.Make(servers, me, persister, kv.applyCh)


	return kv
}
