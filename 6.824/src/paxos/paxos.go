package paxos

//
// Paxos 库，供应用程序引入使用。
// 会有多个应用程序运行，每个应用程序都包含
// 一个 Paxos peer。
//
// 管理一个已达成一致的值序列。
// peer 的集合是固定的。
// 能应对网络故障（分区、消息丢失等）。
// 不做任何持久化存储，因此无法处理崩溃后重启。
//
// 应用程序接口：
//
// px = paxos.Make(peers []string, me int) -- 创建 paxos peer
// px.Start(seq int, v interface{}) -- 对一个新实例开始一致性协商
// px.Status(seq int) (Fate, v interface{}) -- 查询某个实例的状态
// px.Done(seq int) -- 可以忘掉所有 <= seq 的实例
// px.Max() int -- 已知的最高实例序号，若没有则为 -1
// px.Min() int -- 小于该序号的实例已被忘掉
//

import "net"
import "net/rpc"
import "log"

import "os"
import "syscall"
import "sync"
import "sync/atomic"
import "fmt"
import "math/rand"


// px.Status() 的返回值，表示
// 该一致性协商是否已做出决定（decided），
// 还是 Paxos 尚未达成一致，
// 或者曾经达成一致但已被忘掉（即 < Min()）。
type Fate int

const (
	Decided   Fate = iota + 1
	Pending        // 尚未决定。
	Forgotten      // 已决定但被忘掉。
)

type Paxos struct {
	mu         sync.Mutex
	l          net.Listener
	dead       int32 // 供测试使用
	unreliable int32 // 供测试使用
	rpcCount   int32 // 供测试使用
	peers      []string
	me         int // 在 peers[] 中的下标


	// 你的数据放在这里。
}

//
// call() 向服务器 srv 上名为 rpcname 的 handler 发送一个 RPC，
// 参数为 args，等待回复，并把回复保存在 reply 中。
// reply 参数应是一个指向回复结构体的指针。
//
// 返回值：如果服务器有响应返回 true；
// 如果 call() 无法联系到服务器则返回 false。
// 特别是，只有当 call() 返回 true 时 reply 的内容才有效。
//
// 应假定 call() 在等待一段时间
// 收不到服务器回复后，
// 会超时并返回一个错误。
//
// 在 client.go 和 server.go 中，请一律使用 call() 发送所有 RPC。
// 请不要修改这个函数。
//
func call(srv string, name string, args interface{}, reply interface{}) bool {
	c, err := rpc.Dial("unix", srv)
	if err != nil {
		err1 := err.(*net.OpError)
		if err1.Err != syscall.ENOENT && err1.Err != syscall.ECONNREFUSED {
			fmt.Printf("paxos Dial() failed: %v\n", err1)
		}
		return false
	}
	defer c.Close()

	err = c.Call(name, args, reply)
	if err == nil {
		return true
	}

	fmt.Println(err)
	return false
}


//
// 应用程序希望 paxos 对实例 seq 开始
// 一致性协商，提议的值为 v。
// Start() 立即返回；应用程序随后
// 调用 Status() 来查看协商是否/何时
// 达成一致。
//
func (px *Paxos) Start(seq int, v interface{}) {
	// 你的代码放在这里。
}

//
// 本机器上的应用程序已处理完
// 所有 <= seq 的实例。
//
// 更多说明参见 Min() 的注释。
//
func (px *Paxos) Done(seq int) {
	// 你的代码放在这里。
}

//
// 应用程序想了解
// 这个 peer 所知道的
// 最高实例序号。
//
func (px *Paxos) Max() int {
	// 你的代码放在这里。
	return 0
}

//
// Min() 应返回所有 z_i 中的最小值加一，
// 其中 z_i 是 peer i 曾向 Done() 传入过的
// 最大序号。如果某个 peer 从未调用过 Done()，
// 它的 z_i 为 -1。
//
// 要求 Paxos 忘掉它所知道的任何 < Min() 的
// 实例的全部信息。这样做的目的是
// 为长期运行的基于 Paxos 的
// 服务器释放内存。
//
// 为了实现 Min()，各 Paxos peer 需要互相交换
// 它们各自的最高 Done() 参数。这种交换可以
// 捎带在普通的 Paxos 一致性协议消息上进行，
// 因此即使某个 peer 的 Min 直到下一个实例
// 达成一致之前都没有反映出另一个 peer 的 Done()，
// 也是允许的。
//
// Min() 定义为对*所有* Paxos peer 取最小值，
// 这意味着在收到所有 peer 的消息之前 Min() 不能增大。
// 因此如果某个 peer 宕机或不可达，
// 即使所有可达的 peer 都调用了 Done，
// 其他 peer 的 Min() 也不会增大。原因是：
// 当那个不可达的 peer 恢复后，
// 它需要追赶它错过的实例 ——
// 所以其他 peer 不能忘掉
// 这些实例。
//
func (px *Paxos) Min() int {
	// 你的代码放在这里。
	return 0
}

//
// 应用程序想了解这个 peer 是否认为
// 某个实例已经做出决定（decided），
// 如果是，协商一致的值是什么。Status()
// 只需要检查本地 peer 的状态，
// 不应该联系其他 Paxos peer。
//
func (px *Paxos) Status(seq int) (Fate, interface{}) {
	// 你的代码放在这里。
	return Pending, nil
}



//
// 通知该 peer 自行关闭。
// 供测试使用。
// 请不要修改这两个函数。
//
func (px *Paxos) Kill() {
	atomic.StoreInt32(&px.dead, 1)
	if px.l != nil {
		px.l.Close()
	}
}

//
// 该 peer 是否已被要求关闭？
//
func (px *Paxos) isdead() bool {
	return atomic.LoadInt32(&px.dead) != 0
}

// 请不要修改这两个函数。
func (px *Paxos) setunreliable(what bool) {
	if what {
		atomic.StoreInt32(&px.unreliable, 1)
	} else {
		atomic.StoreInt32(&px.unreliable, 0)
	}
}

func (px *Paxos) isunreliable() bool {
	return atomic.LoadInt32(&px.unreliable) != 0
}

//
// 应用程序希望创建一个 paxos peer。
// 所有 paxos peer（包括本 peer）的地址都在 peers[] 中，
// 本服务器的地址是 peers[me]。
//
func Make(peers []string, me int, rpcs *rpc.Server) *Paxos {
	px := &Paxos{}
	px.peers = peers
	px.me = me


	// 你的初始化代码放在这里。

	if rpcs != nil {
		// 调用者会创建 socket 等
		rpcs.Register(px)
	} else {
		rpcs = rpc.NewServer()
		rpcs.Register(px)

		// 准备接收客户端的连接。
		// 要跨网络使用时，把 "unix" 改成 "tcp"。
		os.Remove(peers[me]) // 仅在 "unix" 时需要
		l, e := net.Listen("unix", peers[me])
		if e != nil {
			log.Fatal("listen error: ", e)
		}
		px.l = l

		// 以下代码请不要修改，
		// 也不要做任何破坏它的操作。

		// 创建一个线程来接受 RPC 连接
		go func() {
			for px.isdead() == false {
				conn, err := px.l.Accept()
				if err == nil && px.isdead() == false {
					if px.isunreliable() && (rand.Int63()%1000) < 100 {
						// 丢弃该请求。
						conn.Close()
					} else if px.isunreliable() && (rand.Int63()%1000) < 200 {
						// 处理该请求，但强制丢弃回复。
						c1 := conn.(*net.UnixConn)
						f, _ := c1.File()
						err := syscall.Shutdown(int(f.Fd()), syscall.SHUT_WR)
						if err != nil {
							fmt.Printf("shutdown: %v\n", err)
						}
						atomic.AddInt32(&px.rpcCount, 1)
						go rpcs.ServeConn(conn)
					} else {
						atomic.AddInt32(&px.rpcCount, 1)
						go rpcs.ServeConn(conn)
					}
				} else if err == nil {
					conn.Close()
				}
				if err != nil && px.isdead() == false {
					fmt.Printf("Paxos(%v) accept: %v\n", me, err.Error())
				}
			}
		}()
	}


	return px
}
