package raft

//
// Raft测试框架的支持代码。
//
// 我们在评分时会使用最初的config.go来测试你们的代码。
// 所以,虽然你们可以修改这段代码来帮助调试,但是
// 请在提交之前先用最初的版本测试一遍。
//
// 我们使用最初的config.go文件分级测试你们的代码,所以你们可与修改这边的代码帮助你们调试，
// 请在提交之前测试。

import "labrpc"
import "log"
import "sync"
import "testing"
import "runtime"
import crand "crypto/rand"
import "encoding/base64"
import "sync/atomic"
import "time"
import "fmt"

// 产生随机字符串
func randstring(n int) string {
	b := make([]byte, 2*n)  // 为什么申请了两倍空间？
	crand.Read(b)
	s := base64.URLEncoding.EncodeToString(b)
	return s[0:n]
}

// 构建测试环境对象
type config struct {
	mu        sync.Mutex
	t         *testing.T
	net       *labrpc.Network 	// 模拟网络
	n         int			// 服务器的数量
	done      int32 		// 通知内部线程退出
	// 下面slice的长度都为n
	rafts     []*Raft		// 管理主机实例,数量为n
	applyErr  []string 		// 来自apply channel读取者的错误信息
	connected []bool   		// 每台服务器是否已接入网络
	saved     []*Persister		// 数据持久化：Raft状态值和快照数据
	endnames  [][]string   		// 各自发送目标的端口文件名
	logs      []map[int]int 	// 每台服务器已提交日志条目的副本,每台服务器的日志副本
}

// 构建测试环境
func make_config(t *testing.T, n int, unreliable bool) *config {
	runtime.GOMAXPROCS(4)
	cfg := &config{}
	cfg.t = t
	cfg.net = labrpc.MakeNetwork()		// 构建测试网络
	cfg.n = n
	cfg.applyErr = make([]string, cfg.n)
	cfg.rafts = make([]*Raft, cfg.n)	//  构建cfg.n个Raft实例
	cfg.connected = make([]bool, cfg.n)
	cfg.saved = make([]*Persister, cfg.n)
	cfg.endnames = make([][]string, cfg.n)
	cfg.logs = make([]map[int]int, cfg.n)

	cfg.setunreliable(unreliable)	// 设置网络为不可靠网络

	cfg.net.LongDelays(true)	// 存在长延时的网络

	// 创建一套完整的Raft。
	// 创建raft集合(cfg.n × cfg.n个端点，因为需要互相连接),cfg.n个Raft实例
	for i := 0; i < cfg.n; i++ {
		cfg.logs[i] = map[int]int{}
		cfg.start1(i)	// 构建节点之间的相互连接关系（创建Raft实例）
	}

	// 把所有服务器都连接起来
	// 连接每一个raft实例
	for i := 0; i < cfg.n; i++ {
		cfg.connect(i)
	}

	return cfg
}

// 关闭一台Raft服务器,但保存其持久化状态。
func (cfg *config) crash1(i int) {
	cfg.disconnect(i)
	cfg.net.DeleteServer(i) // 禁用对该服务器的客户端连接。

	cfg.mu.Lock()
	defer cfg.mu.Unlock()

	// 一个全新的persister,以防旧实例
	// 继续更新这个Persister。
	// 但先拷贝旧persister的内容,这样我们总是
	// 把最后一次持久化的状态传给Make()。
	if cfg.saved[i] != nil {
		cfg.saved[i] = cfg.saved[i].Copy()
	}

	rf := cfg.rafts[i]
	if rf != nil {
		cfg.mu.Unlock()
		rf.Kill()
		cfg.mu.Lock()
		cfg.rafts[i] = nil
	}

	if cfg.saved[i] != nil {
		raftlog := cfg.saved[i].ReadRaftState()
		cfg.saved[i] = &Persister{}
		cfg.saved[i].SaveRaftState(raftlog)
	}
}

//
// 启动或重新启动一个Raft。
// 如果已经存在一个,先把它"杀死"。
// 分配新的对外发送端口文件名,和新的
// 状态持久化对象,以隔离该服务器之前的实例。
// 因为我们无法真正杀掉它。
//
// 启动或者重新启动一个Raft实例,如果实例已经存在那么我们下“杀死”（译注：应该只是隔离，重新启动一个新的raft实例）。
// 重新分配一个新的输出端口的文件名(???)和一个新的状态持久化对象，为了隔离之前本机的服务器实例。
// 因为我们不能杀死它。
func (cfg *config) start1(i int) {
	cfg.crash1(i)

	// 一套全新的对外发送ClientEnd名字。
	// 这样,已经崩溃的旧实例的ClientEnds就无法再发送。
	// 一套新鲜的对外ClientEnd名字，所以旧的崩溃实例ClientEnds不能发送。
	cfg.endnames[i] = make([]string, cfg.n)
	for j := 0; j < cfg.n; j++ {
		cfg.endnames[i][j] = randstring(20) // 随机产生的名字,这边产生 cfg.n个名字(需要连接到其他的服务器，创建不同的端点)
	}

	// 一套全新的ClientEnds。
	// 新鲜的ClientEnds集合
	ends := make([]*labrpc.ClientEnd, cfg.n)
	for j := 0; j < cfg.n; j++ {
		ends[j] = cfg.net.MakeEnd(cfg.endnames[i][j]) 	// 创建名为cfg.endnames[i][j]的ClientEnd
		cfg.net.Connect(cfg.endnames[i][j], j)		// cfg.n个节点连接到j（在这边服务器是0,1,2）
		// cfg.endnames[i][j]：索引j表示连接到的服务器，索引i为自身
		// 0 : 0->0 0->1 0->2	00 01 02
		// 1 : 1->0 1->1 1->2	10 11 12
		// 2 : 2->0 2->1 2->2	20 21 22
	}

	cfg.mu.Lock()

	// 一个全新的persister,这样旧实例就不会覆盖
	// 新实例的持久化状态。
	// 但先拷贝旧persister的内容,这样我们总是
	// 把最后一次持久化的状态传给Make()。
	// 一个新的持久化对象，
	if cfg.saved[i] != nil {
		cfg.saved[i] = cfg.saved[i].Copy()
	} else {
		cfg.saved[i] = MakePersister()
	}

	cfg.mu.Unlock()

	// 监听Raft发出的、表示有新消息已提交的消息。
	// 创建channel处理消息
	applyCh := make(chan ApplyMsg)
	go func() {
		for m := range applyCh {
			err_msg := ""
			if m.UseSnapshot {
				// 忽略这条快照消息
				// 忽略快照
			} else if v, ok := (m.Command).(int); ok {
				cfg.mu.Lock()
				// 日志处理

				// 遍历全部的日志系列
				for j := 0; j < len(cfg.logs); j++ {
					if old, oldok := cfg.logs[j][m.Index]; oldok && old != v {
						// 某台服务器已经对这个条目提交了一个不同的值!
						err_msg = fmt.Sprintf("commit index=%v server=%v %v != server=%v %v",
							m.Index, i, m.Command, j, old)
					}
				}

				// 添加日志
				_, prevok := cfg.logs[i][m.Index-1] // map中是否存在key：m.Index-1
				cfg.logs[i][m.Index] = v
				cfg.mu.Unlock()

				// 索引肯定是从开始，排除是一个情况
				// 如果之前的不存在，那么这台服务上面的日志已经乱序
				if m.Index > 1 && prevok == false {
					err_msg = fmt.Sprintf("server %v apply out of order %v", i, m.Index)
				}
			} else {
				err_msg = fmt.Sprintf("committed command %v is not an int", m.Command)
			}

			if err_msg != "" {
				log.Fatalf("apply error: %v\n", err_msg)
				cfg.applyErr[i] = err_msg
				// 出错后继续读取,这样Raft就不会
				// 在持有锁的情况下阻塞...
			}
		}
	}()

	// 创建Raft实例,启动心跳准备超时进行选举
	rf := Make(ends, i, cfg.saved[i], applyCh)

	// 记录自己的位置
	cfg.mu.Lock()
	cfg.rafts[i] = rf
	cfg.mu.Unlock()

	// 创建提供Raft相关方法的实例，添加到本网络
	svc := labrpc.MakeService(rf)
	srv := labrpc.MakeServer()
	srv.AddService(svc)
	cfg.net.AddServer(i, srv)
}

func (cfg *config) cleanup() {
	for i := 0; i < len(cfg.rafts); i++ {
		if cfg.rafts[i] != nil {
			cfg.rafts[i].Kill()
		}
	}
	atomic.StoreInt32(&cfg.done, 1)
}

// 把服务器i接入网络。
// 使服务器在此网络上线
func (cfg *config) connect(i int) {
	// fmt.Printf("连接服务器 %d\n", i)

	cfg.connected[i] = true

	// func (cfg *config) start1(i int)构建的连接关系
	// cfg.endnames[i][j]：索引j表示连接到的服务器，索引i为自身
	// 0 : 0->0 0->1 0->2	00 01 02
	// 1 : 1->0 1->1 1->2	10 11 12
	// 2 : 2->0 2->1 2->2	20 21 22

	// 出站(对外发送)的ClientEnds
	// cfg.endnames[i][j] 是主动连接上来的，所以是outgoing ClientEnds
	for j := 0; j < cfg.n; j++ {
		if cfg.connected[j] {
			endname := cfg.endnames[i][j]
			cfg.net.Enable(endname, true)	// 使连接到这个服务器的客户端上线
		}
	}

	// 入站(接收)的ClientEnds
	// cfg.endnames[j][i] 是被动连接， 所以是incoming ClientEnds
	for j := 0; j < cfg.n; j++ {
		if cfg.connected[j] {
			endname := cfg.endnames[j][i]
			cfg.net.Enable(endname, true)
		}
	}
}

// 把服务器i从网络中断开。
func (cfg *config) disconnect(i int) {
	// fmt.Printf("断开连接服务器 %d\n", i)

	cfg.connected[i] = false

	// 出站(对外发送)的ClientEnds
	for j := 0; j < cfg.n; j++ {
		if cfg.endnames[i] != nil {
			endname := cfg.endnames[i][j]
			cfg.net.Enable(endname, false)
		}
	}

	// 入站(接收)的ClientEnds
	for j := 0; j < cfg.n; j++ {
		if cfg.endnames[j] != nil {
			endname := cfg.endnames[j][i]
			cfg.net.Enable(endname, false)
		}
	}
}

func (cfg *config) rpcCount(server int) int {
	return cfg.net.GetCount(server)
}

func (cfg *config) setunreliable(unrel bool) {
	cfg.net.Reliable(!unrel)
}

func (cfg *config) setlongreordering(longrel bool) {
	cfg.net.LongReordering(longrel)
}

// 检查恰好只有一个leader。
// 尝试几次,以防需要重新选举。
// 检测是否存在领导者， 尝试几次，以便需要重新选举。
func (cfg *config) checkOneLeader() int {
	for iters := 0; iters < 10; iters++ {
		time.Sleep(500 * time.Millisecond)

		leaders := make(map[int][]int)	// key:currentTerm, value: 切片类型(Raft实例的索引)
		for i := 0; i < cfg.n; i++ {
			if cfg.connected[i] {
				if t, leader := cfg.rafts[i].GetState(); leader {
					leaders[t] = append(leaders[t], i)   // 获取领导者个数
				}
			}
		}

		lastTermWithLeader := -1
		for t, lds := range leaders {
			if len(lds) > 1 {
				cfg.t.Fatalf("term %d has %d (>1) leaders", t, len(lds))
			}
			if t > lastTermWithLeader {
				lastTermWithLeader = t
			}
		}

		if len(leaders) != 0 {
			return leaders[lastTermWithLeader][0]  // 找到领导者，并返回领导者索引
		}
	}
	cfg.t.Fatalf("expected one leader, got none")
	return -1
}

// 检查所有服务器对term达成一致。
func (cfg *config) checkTerms() int {
	term := -1
	for i := 0; i < cfg.n; i++ {
		if cfg.connected[i] {
			xterm, _ := cfg.rafts[i].GetState()
			if term == -1 {
				term = xterm
			} else if term != xterm {
				cfg.t.Fatalf("servers disagree on term")
			}
		}
	}
	return term
}

// 检查不存在leader
func (cfg *config) checkNoLeader() {
	for i := 0; i < cfg.n; i++ {
		if cfg.connected[i] {
			_, is_leader := cfg.rafts[i].GetState()
			if is_leader {
				cfg.t.Fatalf("expected no leader, but %v claims to be leader", i)
			}
		}
	}
}

// 有多少台服务器认为某个日志条目已被提交?
func (cfg *config) nCommitted(index int) (int, interface{}) {
	count := 0
	cmd := -1
	for i := 0; i < len(cfg.rafts); i++ {
		if cfg.applyErr[i] != "" {
			cfg.t.Fatal(cfg.applyErr[i])
		}

		cfg.mu.Lock()
		cmd1, ok := cfg.logs[i][index]
		cfg.mu.Unlock()

		if ok {
			if count > 0 && cmd != cmd1 {
				cfg.t.Fatalf("committed values do not match: index %v, %v, %v\n",
					index, cmd, cmd1)
			}
			count += 1
			cmd = cmd1
		}
	}
	return count, cmd
}

// 等待至少n台服务器提交。
// 但不要永远等待下去。
func (cfg *config) wait(index int, n int, startTerm int) interface{} {
	to := 10 * time.Millisecond
	for iters := 0; iters < 30; iters++ {
		nd, _ := cfg.nCommitted(index)
		if nd >= n {
			break
		}
		time.Sleep(to)
		if to < time.Second {
			to *= 2
		}
		if startTerm > -1 {
			for _, r := range cfg.rafts {
				if t, _ := r.GetState(); t > startTerm {
					// 有人已经进入了新的term
					// 无法再保证我们会"获胜"
					return -1
				}
			}
		}
	}
	nd, cmd := cfg.nCommitted(index)
	if nd < n {
		cfg.t.Fatalf("only %d decided for index %d; wanted %d\n",
			nd, index, n)
	}
	return cmd
}

// 完成一次完整的一致性复制。
// 最初可能会选错leader,
// 放弃之后还得重新提交。
// 大约10秒之后就完全放弃。
// 间接地检查了所有服务器对
// 同一个值达成一致,因为nCommitted()会检查这一点,
// 读取applyCh的线程也会检查。
// 返回index。
func (cfg *config) one(cmd int, expectedServers int) int {
	t0 := time.Now()
	starts := 0
	for time.Since(t0).Seconds() < 10 {
		// 尝试所有服务器,也许其中一台就是leader。
		index := -1
		for si := 0; si < cfg.n; si++ {
			starts = (starts + 1) % cfg.n
			var rf *Raft
			cfg.mu.Lock()
			if cfg.connected[starts] {
				rf = cfg.rafts[starts]
			}
			cfg.mu.Unlock()
			if rf != nil {
				index1, _, ok := rf.Start(cmd)
				if ok {
					index = index1
					break
				}
			}
		}

		if index != -1 {
			// 有人声称自己是leader,并且
			// 已经提交了我们的命令;等待一段时间以达成共识。
			t1 := time.Now()
			for time.Since(t1).Seconds() < 2 {
				nd, cmd1 := cfg.nCommitted(index)
				if nd > 0 && nd >= expectedServers {
					// 已提交
					if cmd2, ok := cmd1.(int); ok && cmd2 == cmd {
						// 而且它正是我们提交的那条命令。
						return index
					}
				}
				time.Sleep(20 * time.Millisecond)
			}
		} else {
			time.Sleep(50 * time.Millisecond)
		}
	}
	cfg.t.Fatalf("one(%v) failed to reach agreement", cmd)
	return -1
}
