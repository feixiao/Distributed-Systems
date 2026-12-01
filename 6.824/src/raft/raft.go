package raft

//
// 这是Raft必须向服务(或测试者)暴露的API大纲。
// 关于每个函数的更多细节,参见下面的注释。
//
// rf = Make(...)
//   创建一个新的Raft服务器。
// rf.Start(command interface{}) (index, term, isleader)
//   开始对一个新的日志条目进行一致性复制。
// rf.GetState() (term, isLeader)
//   询问一个Raft它当前的term,以及它是否认为自己就是leader。
// ApplyMsg
//   每当一个新条目被提交到日志中,每个Raft peer
//   都应该向同一台服务器上的服务(或测试者)
//   发送一个ApplyMsg。
//

import "sync"
import "labrpc"

// import "bytes"
// import "encoding/gob"



//
// 每当一个Raft peer意识到后续日志条目已被提交时,
// 该peer就应该通过传给Make()的applyCh,向同一台
// 服务器上的服务(或测试者)发送一个ApplyMsg。
//
type ApplyMsg struct {
	Index       int
	Command     interface{}
	UseSnapshot bool   // lab2中忽略;仅在lab3中使用
	Snapshot    []byte // lab2中忽略;仅在lab3中使用
}

//
// 一个实现单个Raft peer的Go对象。
//
type Raft struct {
	mu        sync.Mutex
	peers     []*labrpc.ClientEnd
	persister *Persister
	me        int // 在peers[]中的索引

	// 你的数据放在这里。
	// 查看论文中的图2,它描述了一个
	// Raft服务器必须维护哪些状态。
	// 查看论文的图2部分，可知

	/*
	 * 全部服务器上面的可持久化状态:
	 *  currentTerm 	服务器看到的最近Term(第一次启动的时候为0,后面单调递增)
	 *  votedFor     	当前Term收到的投票候选 (如果没有就为null)
	 *  log[]        	日志项; 每个日志项包含机器状态和被leader接收的Term(first index is 1)
         */
	//  删除代码部分
	/*
	 * 全部服务器上面的不稳定状态:
	 *	commitIndex 	已经被提交的最新的日志索引(第一次为0,后面单调递增)
	 *	lastApplied      已经应用到服务器状态的最新的日志索引(第一次为0,后面单调递增)
	*/
	//  删除代码部分

	/*
	 * leader上面使用的不稳定状态（完成选举之后需要重新初始化）
	 *	nextIndex[]	
	 *
	 *
	*/

}

// 返回currentTerm以及本服务器
// 是否认为自己是leader。
func (rf *Raft) GetState() (int, bool) {
	var term int
	var isleader bool
	// 你的代码写在这里。
	return term, isleader
}

//
// 将Raft的持久化状态保存到稳定存储中,
// 以便在崩溃并重启之后可以取回。
// 参见论文图2,了解哪些状态需要被持久化。
//
func (rf *Raft) persist() {
	// 你的代码写在这里。
	// 例如:
	// w := new(bytes.Buffer)
	// e := gob.NewEncoder(w)
	// e.Encode(rf.xxx)
	// e.Encode(rf.yyy)
	// data := w.Bytes()
	// rf.persister.SaveRaftState(data)
}

//
// 恢复先前已持久化的状态。
//
func (rf *Raft) readPersist(data []byte) {
	// 你的代码写在这里。
	// 例如:
	// r := bytes.NewBuffer(data)
	// d := gob.NewDecoder(r)
	// d.Decode(&rf.xxx)
	// d.Decode(&rf.yyy)
}




//
// RequestVote RPC参数结构示例。
//
type RequestVoteArgs struct {
	// 你的数据放在这里。
}

//
// RequestVote RPC返回值结构示例。
//
type RequestVoteReply struct {
	// 你的数据放在这里。
}

//
// RequestVote RPC处理函数示例。
//
func (rf *Raft) RequestVote(args RequestVoteArgs, reply *RequestVoteReply) {
	// 你的代码写在这里。
}

//
// 向某台服务器发送RequestVote RPC的示例代码。
// server是目标服务器在rf.peers[]中的索引。
// 期望RPC参数放在args中。
// 会用RPC返回值填充*reply,所以调用者应该
// 传入&reply。
// 传给Call()的args和reply的类型,必须与处理
// 函数中声明的参数类型完全一致(包括是否为指针)。
//
// 如果labrpc说RPC已成功送达,则返回true。
//
// 如果你发现RPC无法正常工作,请检查你是否把
// 通过RPC传输的struct中的所有字段名都首字母大写了,
// 并且调用者是用&传入了reply struct的地址,而不是
// struct本身。
//
func (rf *Raft) sendRequestVote(server int, args RequestVoteArgs, reply *RequestVoteReply) bool {
	ok := rf.peers[server].Call("Raft.RequestVote", args, reply)
	return ok
}


//
// 使用Raft的服务(例如一个k/v服务器)想要开始对下一条要追加到
// Raft日志的命令进行一致性复制。如果本服务器不是leader,
// 返回false。否则开始一致性复制并立即返回。没有任何
// 保证说这条命令最终一定会被提交到Raft日志中,因为leader
// 可能会故障,或者输掉一次选举。
//
// 第一个返回值是这条命令(如果被提交)在日志中的索引。
// 第二个返回值是当前term。第三个返回值在本服务器
// 认为自己是leader时为true。
//
func (rf *Raft) Start(command interface{}) (int, int, bool) {
	index := -1
	term := -1
	isLeader := true


	return index, term, isLeader
}

//
// 当某个Raft实例不再需要时,测试者会调用Kill()。
// 你不需要在Kill()中做任何事情,但做一些事可能更方便,
// 比如(例如)关闭这个实例的调试输出。
//
func (rf *Raft) Kill() {
	// 如果你愿意,可以写自己的代码。
}

//
// 服务或测试者想要创建一个Raft服务器。所有Raft服务器
// (包括本服务器)的地址都在peers[]中,本服务器的地址是
// peers[me]。所有服务器的peers[]数组顺序相同。persister
// 是这个服务器用来保存其持久化状态的地方,并且初始时也持有
// 最近一次保存的状态(如果有的话)。applyCh是一个channel,
// 测试者或服务期望Raft通过它发送ApplyMsg消息。
// Make()必须快速返回,所以它应该为任何长时间运行的工作
// 启动goroutine。
//
// 建一个Raft端点。
// peers参数是通往其他Raft端点处于连接状态下的RPC连接。
// me参数是自己在端点数组中的索引。
func Make(peers []*labrpc.ClientEnd, me int,
	persister *Persister, applyCh chan ApplyMsg) *Raft {
	rf := &Raft{}
	rf.peers = peers
	rf.persister = persister
	rf.me = me

	// 你的初始化代码写在这里。

	// 从崩溃前持久化的状态中初始化
	rf.readPersist(persister.ReadRaftState())


	return rf
}
