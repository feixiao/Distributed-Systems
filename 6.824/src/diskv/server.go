package diskv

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
import "encoding/base32"
import "math/rand"
import "shardmaster"
import "io/ioutil"
import "strconv"


const Debug = 0

func DPrintf(format string, a ...interface{}) (n int, err error) {
	if Debug > 0 {
		log.Printf(format, a...)
	}
	return
}


type Op struct {
	// 你的定义放这里。
}


type DisKV struct {
	mu         sync.Mutex
	l          net.Listener
	me         int
	dead       int32 // 用于测试
	unreliable int32 // 用于测试
	sm         *shardmaster.Clerk
	px         *paxos.Paxos
	dir        string // 每个副本有自己的数据目录

	gid int64 // 我的复制组 ID

	// 你的定义放这里。
}

//
// 下面这些便捷函数可能有用，用于
// 读写 key/value 文件，以及
// 读写整个 shard。
// 把每个 shard 的 key 文件放在
// 一个单独的目录中。
//

func (kv *DisKV) shardDir(shard int) string {
	d := kv.dir + "/shard-" + strconv.Itoa(shard) + "/"
	// 需要时创建目录。
	_, err := os.Stat(d)
	if err != nil {
		if err := os.Mkdir(d, 0777); err != nil {
			log.Fatalf("Mkdir(%v): %v", d, err)
		}
	}
	return d
}

// 不能把 key 直接用作文件名，
// 因为它们可能包含 / 这类麻烦字符。
// 对 key 做 base32 编码得到文件名。
// 用 base32 而不是 base64，因为 Mac 的
// 文件名不区分大小写。
func (kv *DisKV) encodeKey(key string) string {
	return base32.StdEncoding.EncodeToString([]byte(key))
}

func (kv *DisKV) decodeKey(filename string) (string, error) {
	key, err := base32.StdEncoding.DecodeString(filename)
	return string(key), err
}

// 读取一个 key 的文件内容。
func (kv *DisKV) fileGet(shard int, key string) (string, error) {
	fullname := kv.shardDir(shard) + "/key-" + kv.encodeKey(key)
	content, err := ioutil.ReadFile(fullname)
	return string(content), err
}

// 替换一个 key 的文件内容。
// 用 rename() 使替换相对于崩溃是原子的。
func (kv *DisKV) filePut(shard int, key string, content string) error {
	fullname := kv.shardDir(shard) + "/key-" + kv.encodeKey(key)
	tempname := kv.shardDir(shard) + "/temp-" + kv.encodeKey(key)
	if err := ioutil.WriteFile(tempname, []byte(content), 0666); err != nil {
		return err
	}
	if err := os.Rename(tempname, fullname); err != nil {
		return err
	}
	return nil
}

// 返回给定 shard 中每个 key 文件的内容。
func (kv *DisKV) fileReadShard(shard int) map[string]string {
	m := map[string]string{}
	d := kv.shardDir(shard)
	files, err := ioutil.ReadDir(d)
	if err != nil {
		log.Fatalf("fileReadShard could not read %v: %v", d, err)
	}
	for _, fi := range files {
		n1 := fi.Name()
		if n1[0:4] == "key-" {
			key, err := kv.decodeKey(n1[4:])
			if err != nil {
				log.Fatalf("fileReadShard bad file name %v: %v", n1, err)
			}
			content, err := kv.fileGet(shard, key)
			if err != nil {
				log.Fatalf("fileReadShard fileGet failed for %v: %v", key, err)
			}
			m[key] = content
		}
	}
	return m
}

// 替换整个 shard 目录。
func (kv *DisKV) fileReplaceShard(shard int, m map[string]string) {
	d := kv.shardDir(shard)
	os.RemoveAll(d) // 删除 shard 中所有现存文件。
	for k, v := range m {
		kv.filePut(shard, k, v)
	}
}


func (kv *DisKV) Get(args *GetArgs, reply *GetReply) error {
	// 你的代码放这里。
	return nil
}

// 客户端 Put 和 Append 请求的 RPC 处理器
func (kv *DisKV) PutAppend(args *PutAppendArgs, reply *PutAppendReply) error {
	// 你的代码放这里。
	return nil
}

//
// 询问 shardmaster 是否有新配置，
// 如果有，重新配置。
//
func (kv *DisKV) tick() {
	// 你的代码放这里。
}

// 让服务器关闭自己。
// 请不要修改这两个函数。
func (kv *DisKV) kill() {
	atomic.StoreInt32(&kv.dead, 1)
	kv.l.Close()
	kv.px.Kill()
}

// 调用它来查看服务器是否已死。
func (kv *DisKV) isdead() bool {
	return atomic.LoadInt32(&kv.dead) != 0
}

// 请不要修改这两个函数。
func (kv *DisKV) Setunreliable(what bool) {
	if what {
		atomic.StoreInt32(&kv.unreliable, 1)
	} else {
		atomic.StoreInt32(&kv.unreliable, 0)
	}
}

func (kv *DisKV) isunreliable() bool {
	return atomic.LoadInt32(&kv.unreliable) != 0
}

//
// 启动一个 shardkv 服务器。
// gid 是该服务器所在复制组的 ID。
// shardmasters[] 包含实现 shardmaster 的
//   各服务器的端口。
// servers[] 包含本复制组中
//   各服务器的端口。
// Me 是该服务器在 servers[] 中的下标。
// dir 是该副本应该在其中存储
//   所有文件的目录名。
//   每个副本被传入一个不同的目录。
// 该服务器第一次启动时 restart 为 false，
// 崩溃后重启或崩溃并丢失磁盘后重启时为 true，
//   表示这是一次重启。
//
func StartServer(gid int64, shardmasters []string,
	servers []string, me int, dir string, restart bool) *DisKV {

	kv := new(DisKV)
	kv.me = me
	kv.gid = gid
	kv.sm = shardmaster.MakeClerk(shardmasters)
	kv.dir = dir

	// 你的初始化代码放这里。
	// 不要调用 Join()。

	// log.SetOutput(ioutil.Discard)

	gob.Register(Op{})

	rpcs := rpc.NewServer()
	rpcs.Register(kv)

	kv.px = paxos.Make(servers, me, rpcs)

	// log.SetOutput(os.Stdout)



	os.Remove(servers[me])
	l, e := net.Listen("unix", servers[me])
	if e != nil {
		log.Fatal("listen error: ", e)
	}
	kv.l = l

	// 请不要修改下面的任何代码，
	// 也不要做任何篡改它的尝试。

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
				fmt.Printf("DisKV(%v) accept: %v\n", me, err.Error())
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
