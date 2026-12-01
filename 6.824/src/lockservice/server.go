package lockservice

import "net"
import "net/rpc"
import "log"
import "sync"
import "fmt"
import "os"
import "io"
import "time"

type LockServer struct {
	mu    sync.Mutex
	l     net.Listener
	dead  bool // 供 test_test.go 使用
	dying bool // 供 test_test.go 使用

	am_primary bool   // 我是不是主服务器？
	backup     string // 备份服务器的端口

	// 对每个锁名，它是否已被锁定？
	locks map[string]bool
}


//
// 服务器端 Lock RPC 的 handler。
//
// 你将不得不修改这个函数
//
func (ls *LockServer) Lock(args *LockArgs, reply *LockReply) error {
	ls.mu.Lock()
	defer ls.mu.Unlock()


	locked, _ := ls.locks[args.Lockname]

	if locked {
		reply.OK = false
	} else {
		reply.OK = true
		ls.locks[args.Lockname] = true
	}

	return nil
}

//
// 服务器端 Unlock RPC 的 handler。
//
func (ls *LockServer) Unlock(args *UnlockArgs, reply *UnlockReply) error {

	// 你的代码放在这里。

	return nil
}

//
// 通知服务器自行关闭。
// 供测试使用。
// 请不要修改这个。
//
func (ls *LockServer) kill() {
	ls.dead = true
	ls.l.Close()
}

//
// 一个 hack，让 test_test.go 能够使得主服务器
// 处理一个 RPC 却不发送回复。不能用 shutdown()
// 这个技巧，因为那会让客户端立即收到错误，
// 在 primary 发送回复之前就转而去联系 backup。
// 请不要修改任何与 DeafConn 相关的代码。
//
type DeafConn struct {
	c io.ReadWriteCloser
}

func (dc DeafConn) Write(p []byte) (n int, err error) {
	return len(p), nil
}
func (dc DeafConn) Close() error {
	return dc.c.Close()
}
func (dc DeafConn) Read(p []byte) (n int, err error) {
	return dc.c.Read(p)
}

func StartServer(primary string, backup string, am_primary bool) *LockServer {
	ls := new(LockServer)
	ls.backup = backup
	ls.am_primary = am_primary
	ls.locks = map[string]bool{}

	// 你的初始化代码放在这里。


	me := ""
	if am_primary {
		me = primary
	} else {
		me = backup
	}

	// 让 net/rpc 了解我们的 RPC 服务器和各 handler。
	rpcs := rpc.NewServer()
	rpcs.Register(ls)

	// 准备接收客户端的连接。
	// 要跨网络使用时，把 "unix" 改成 "tcp"。
	os.Remove(me) // 仅在 "unix" 时需要
	l, e := net.Listen("unix", me)
	if e != nil {
		log.Fatal("listen error: ", e)
	}
	ls.l = l

	// 以下代码请不要修改，
	// 也不要做任何破坏它的操作。

	// 创建一个线程来接受客户端的 RPC 连接。
	go func() {
		for ls.dead == false {
			conn, err := ls.l.Accept()
			if err == nil && ls.dead == false {
				if ls.dying {
					// 处理该请求，但强制丢弃回复。

					// 没有这一步的话连接永远不会被关闭，
					// 因为 ServeConn() 还在等待更多请求。
					// test_test.go 依赖这个两秒的延迟。
					go func() {
						time.Sleep(2 * time.Second)
						conn.Close()
					}()
					ls.l.Close()

					// 这个对象的类型正是 ServeConn 所期望的，
					// 但它会丢弃写入（即丢弃 RPC 的回复）。
					deaf_conn := DeafConn{c: conn}

					rpcs.ServeConn(deaf_conn)

					ls.dead = true
				} else {
					go rpcs.ServeConn(conn)
				}
			} else if err == nil {
				conn.Close()
			}
			if err != nil && ls.dead == false {
				fmt.Printf("LockServer(%v) accept: %v\n", me, err.Error())
				ls.kill()
			}
		}
	}()

	return ls
}
