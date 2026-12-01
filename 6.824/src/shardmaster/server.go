package shardmaster


import "raft"
import "labrpc"
import "sync"
import "encoding/gob"


type ShardMaster struct {
	mu      sync.Mutex
	me      int
	rf      *raft.Raft
	applyCh chan raft.ApplyMsg

	// 你的数据放这里。

	configs []Config // 以 config num 为下标
}


type Op struct {
	// 你的数据放这里。
}


func (sm *ShardMaster) Join(args *JoinArgs, reply *JoinReply) {
	// 你的代码放这里。
}

func (sm *ShardMaster) Leave(args *LeaveArgs, reply *LeaveReply) {
	// 你的代码放这里。
}

func (sm *ShardMaster) Move(args *MoveArgs, reply *MoveReply) {
	// 你的代码放这里。
}

func (sm *ShardMaster) Query(args *QueryArgs, reply *QueryReply) {
	// 你的代码放这里。
}


//
// 测试器在某个 ShardMaster 实例不再需要时调用 Kill()。
// 你不需要在 Kill() 中做任何事情，但做一些事情也许很方便
// （例如）关闭来自该实例的调试输出。
//
func (sm *ShardMaster) Kill() {
	sm.rf.Kill()
	// 你的代码放这里（如果你愿意的话）。
}

// shardkv 的测试器需要它
func (sm *ShardMaster) Raft() *raft.Raft {
	return sm.rf
}

//
// servers[] 包含那组将通过 Paxos 协作、
// 组成容错 shardmaster 服务的服务器
// 的端口。me 是当前服务器在 servers[] 中的下标。
//
func StartServer(servers []*labrpc.ClientEnd, me int, persister *raft.Persister) *ShardMaster {
	sm := new(ShardMaster)
	sm.me = me

	sm.configs = make([]Config, 1)
	sm.configs[0].Groups = map[int][]string{}

	gob.Register(Op{})
	sm.applyCh = make(chan raft.ApplyMsg)
	sm.rf = raft.Make(servers, me, persister, sm.applyCh)

	// 你的代码放这里。

	return sm
}
