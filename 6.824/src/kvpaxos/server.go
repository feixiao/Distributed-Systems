package kvpaxos

import "net"
import "fmt"
import "net/rpc"
import "log"
import "paxos"
import "sync"
import "sync/atomic"
import "os"
import "syscall"
import "encoding/gob"
import "math/rand"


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

type KVPaxos struct {
	mu         sync.Mutex
	l          net.Listener
	me         int
	dead       int32 // 供测试使用
	unreliable int32 // 供测试使用
	px         *paxos.Paxos

	// 你的定义放在这里。
}


func (kv *KVPaxos) Get(args *GetArgs, reply *GetReply) error {
	// 你的代码放在这里。
	return nil
}

func (kv *KVPaxos) PutAppend(args *PutAppendArgs, reply *PutAppendReply) error {
	// 你的代码放在这里。

	return nil
}

// 通知服务器自行关闭。
// 请不要修改这两个函数。
func (kv *KVPaxos) kill() {
	DPrintf("Kill(%d): die\n", kv.me)
	atomic.StoreInt32(&kv.dead, 1)
	kv.l.Close()
	kv.px.Kill()
}

// 调用此函数以检查服务器是否已关闭。
func (kv *KVPaxos) isdead() bool {
	return atomic.LoadInt32(&kv.dead) != 0
}

// 请不要修改这两个函数。
func (kv *KVPaxos) setunreliable(what bool) {
	if what {
		atomic.StoreInt32(&kv.unreliable, 1)
	} else {
		atomic.StoreInt32(&kv.unreliable, 0)
	}
}

func (kv *KVPaxos) isunreliable() bool {
	return atomic.LoadInt32(&kv.unreliable) != 0
}

//
// servers[] 包含一组将通过 Paxos 协作、
// 共同构成容错 key/value 服务的服务器各自的地址。
// me 是当前服务器在 servers[] 中的下标。
//
func StartServer(servers []string, me int) *KVPaxos {
	// 对你希望 Go 的 RPC 库能序列化/反序列化的
	// 结构体调用 gob.Register。
	gob.Register(Op{})

	kv := new(KVPaxos)
	kv.me = me

	// 你的初始化代码放在这里。

	rpcs := rpc.NewServer()
	rpcs.Register(kv)

	kv.px = paxos.Make(servers, me, rpcs)

	os.Remove(servers[me])
	l, e := net.Listen("unix", servers[me])
	if e != nil {
		log.Fatal("listen error: ", e)
	}
	kv.l = l


	// 以下代码请不要修改，
	// 也不要做任何破坏它的操作。

	go func() {
		for kv.isdead() == false {
			conn, err := kv.l.Accept()
			if err == nil && kv.isdead() == false {
				if kv.isunreliable() && (rand.Int63()%1000) < 100 {
					// 丢弃该请求。
					conn.Close()
				} else if kv.isunreliable() && (rand.Int63()%1000) < 200 {
					// 处理该请求，但强制丢弃回复。
					c1 := conn.(*net.UnixConn)
					f, _ := c1.File()
					err := syscall.Shutdown(int(f.Fd()), syscall.SHUT_WR)
					if err != nil {
						fmt.Printf("shutdown: %v\n", err)
					}
					go rpcs.ServeConn(conn)
				} else {
					go rpcs.ServeConn(conn)
				}
			} else if err == nil {
				conn.Close()
			}
			if err != nil && kv.isdead() == false {
				fmt.Printf("KVPaxos(%v) accept: %v\n", me, err.Error())
				kv.kill()
			}
		}
	}()

	return kv
}
