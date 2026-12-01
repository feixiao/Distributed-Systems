package shardkv

import "net"
import "fmt"
import "net/rpc"
import "log"
import "time"
import "paxos"
import "sync"
import "sync/atomic"
import "os"
import "syscall"
import "encoding/gob"
import "math/rand"
import "shardmaster"


const Debug = 0

func DPrintf(format string, a ...interface{}) (n int, err error) {
	if Debug > 0 {
		log.Printf(format, a...)
	}
	return
}


type Op struct {
	// 你的定义放在这里。
}


type ShardKV struct {
	mu         sync.Mutex
	l          net.Listener
	me         int
	dead       int32 // 用于测试
	unreliable int32 // 用于测试
	sm         *shardmaster.Clerk
	px         *paxos.Paxos

	gid int64 // 我的复制组 ID

	// 你的定义放在这里。
}


func (kv *ShardKV) Get(args *GetArgs, reply *GetReply) error {
	// 你的代码放在这里。
	return nil
}

// 处理客户端 Put 和 Append 请求的 RPC 处理器
func (kv *ShardKV) PutAppend(args *PutAppendArgs, reply *PutAppendReply) error {
	// 你的代码放在这里。
	return nil
}

//
// 向 shardmaster 询问是否有新的配置；
// 如果有，就重新配置。
//
func (kv *ShardKV) tick() {
}

// 让服务器自我关闭。
// 请不要修改这两个函数。
func (kv *ShardKV) kill() {
	atomic.StoreInt32(&kv.dead, 1)
	kv.l.Close()
	kv.px.Kill()
}

// 调用它以判断服务器是否已经死亡。
func (kv *ShardKV) isdead() bool {
	return atomic.LoadInt32(&kv.dead) != 0
}

// 请不要修改这两个函数。
func (kv *ShardKV) Setunreliable(what bool) {
	if what {
		atomic.StoreInt32(&kv.unreliable, 1)
	} else {
		atomic.StoreInt32(&kv.unreliable, 0)
	}
}

func (kv *ShardKV) isunreliable() bool {
	return atomic.LoadInt32(&kv.unreliable) != 0
}

//
// 启动一个 shardkv 服务器。
// gid 是该服务器所属复制组的 ID。
// shardmasters[] 包含实现了
//   shardmaster 的各服务器的端口。
// servers[] 包含本复制组中各服务器
//   的端口。
// me 是本服务器在 servers[] 中的下标。
//
func StartServer(gid int64, shardmasters []string,
	servers []string, me int) *ShardKV {
	gob.Register(Op{})

	kv := new(ShardKV)
	kv.me = me
	kv.gid = gid
	kv.sm = shardmaster.MakeClerk(shardmasters)

	// 你的初始化代码放在这里。
	// 不要调用 Join()。

	rpcs := rpc.NewServer()
	rpcs.Register(kv)

	kv.px = paxos.Make(servers, me, rpcs)


	os.Remove(servers[me])
	l, e := net.Listen("unix", servers[me])
	if e != nil {
		log.Fatal("listen error: ", e)
	}
	kv.l = l

	// 请不要修改下面的任何代码，
	// 也不要做任何破坏它的动作。

	go func() {
		for kv.isdead() == false {
			conn, err := kv.l.Accept()
			if err == nil && kv.isdead() == false {
				if kv.isunreliable() && (rand.Int63()%1000) < 100 {
					// 丢弃该请求。
					conn.Close()
				} else if kv.isunreliable() && (rand.Int63()%1000) < 200 {
					// 处理该请求，但强制丢弃应答。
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
				fmt.Printf("ShardKV(%v) accept: %v\n", me, err.Error())
				kv.kill()
			}
		}
	}()

	go func() {
		for kv.isdead() == false {
			kv.tick()
			time.Sleep(250 * time.Millisecond)
		}
	}()

	return kv
}
