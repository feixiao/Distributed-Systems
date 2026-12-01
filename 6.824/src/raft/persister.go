package raft

//
// 为Raft和kvraft提供支持，用于保存需要持久化的
// Raft状态（日志等）以及k/v服务器快照。
//
// 我们在评分时会用最初的persister.go来测试你们的代码。
// 所以，虽然你们可以修改这段代码来帮助调试，但是
// 请在提交之前先用最初的版本测试一遍。
//

import "sync"

// 持久化对象
type Persister struct {
	mu        sync.Mutex	// 锁保护
	raftstate []byte 	// Raft状态值
	snapshot  []byte	// 快照数据
}

// 创建
func MakePersister() *Persister {
	return &Persister{}
}

// 拷贝持久化对象
func (ps *Persister) Copy() *Persister {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	np := MakePersister()
	// 居然是浅拷贝,数据变化相互影响
	np.raftstate = ps.raftstate
	np.snapshot = ps.snapshot
	return np
}

// 保存数据到持久化对象
func (ps *Persister) SaveRaftState(data []byte) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.raftstate = data
}

// 获取持久化数据
func (ps *Persister) ReadRaftState() []byte {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return ps.raftstate
}

// 获取Raft状态数据的大小
func (ps *Persister) RaftStateSize() int {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return len(ps.raftstate)
}

// 保存快照数据
func (ps *Persister) SaveSnapshot(snapshot []byte) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.snapshot = snapshot
}

// 获取快照数据
func (ps *Persister) ReadSnapshot() []byte {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return ps.snapshot
}
