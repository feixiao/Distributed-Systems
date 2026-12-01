package shardkv


// import "shardmaster"
import "labrpc"
import "raft"
import "sync"
import "encoding/gob"



type Op struct {
	// 你的定义放这里。
	// 字段名必须以大写字母开头，
	// 否则 RPC 会出错。
}

type ShardKV struct {
	mu           sync.Mutex
	me           int
	rf           *raft.Raft
	applyCh      chan raft.ApplyMsg
	make_end     func(string) *labrpc.ClientEnd
	gid          int
	masters      []*labrpc.ClientEnd
	maxraftstate int // 日志增长到这个大小时做快照

	// 你的定义放这里。
}


func (kv *ShardKV) Get(args *GetArgs, reply *GetReply) {
	// 你的代码放这里。
}

func (kv *ShardKV) PutAppend(args *PutAppendArgs, reply *PutAppendReply) {
	// 你的代码放这里。
}

//
// 测试器在某个 ShardKV 实例不再需要时调用 Kill()。
// 你不需要在 Kill() 中做任何事情，但做一些事情也许很方便
// （例如）关闭来自该实例的调试输出。
//
func (kv *ShardKV) Kill() {
	kv.rf.Kill()
	// 你的代码放这里（如果你愿意的话）。
}


//
// servers[] 包含本组中各服务器的端口。
//
// me 是当前服务器在 servers[] 中的下标。
//
// k/v 服务器应该用 persister.SaveSnapshot() 存储快照，
// Raft 应该用 persister.SaveRaftState() 保存它的状态（包括
// 日志）。
//
// 当 Raft 已保存的状态超过 maxraftstate 字节时，
// k/v 服务器应该做快照，以便 Raft 可以回收它的日志。
// 如果 maxraftstate 是 -1，你不需要做快照。
//
// gid 是本组的 GID，用于与 shardmaster 交互。
//
// 把 masters[] 传给 shardmaster.MakeClerk()，
// 这样你就能向 shardmaster 发送 RPC。
//
// make_end(servername) 把 Config.Groups[gid][i]
// 中的服务器名字转换成一个可以发送 RPC 的
// labrpc.ClientEnd。你需要用它向其他组发送 RPC。
//
// 看看 client.go 里如何用 masters[] 和 make_end()
// 向拥有某个特定 shard 的组发送 RPC 的示例。
//
// StartServer() 必须很快返回，因此对任何长期运行的
// 工作，它应该启动 goroutine 去做。
//
func StartServer(servers []*labrpc.ClientEnd, me int, persister *raft.Persister, maxraftstate int, gid int, masters []*labrpc.ClientEnd, make_end func(string) *labrpc.ClientEnd) *ShardKV {
	// 对你想让 Go 的 RPC 库进行
	// 序列化/反序列化的结构体调用 gob.Register。
	gob.Register(Op{})

	kv := new(ShardKV)
	kv.me = me
	kv.maxraftstate = maxraftstate
	kv.make_end = make_end
	kv.gid = gid
	kv.masters = masters

	// 你的初始化代码放这里。

	// 要联系 shardmaster，可以用类似下面的方式：
	// kv.mck = shardmaster.MakeClerk(kv.masters)

	kv.applyCh = make(chan raft.ApplyMsg)
	kv.rf = raft.Make(servers, me, persister, kv.applyCh)


	return kv
}
