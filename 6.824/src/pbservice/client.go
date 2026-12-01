package pbservice

import "viewservice"
import "net/rpc"
import "fmt"

import "crypto/rand"
import "math/big"


type Clerk struct {
	vs *viewservice.Clerk
	// 你的声明放这里
}

// 这可能用得上。
func nrand() int64 {
	max := big.NewInt(int64(1) << 62)
	bigx, _ := rand.Int(rand.Reader, max)
	x := bigx.Int64()
	return x
}

func MakeClerk(vshost string, me string) *Clerk {
	ck := new(Clerk)
	ck.vs = viewservice.MakeClerk(me, vshost)
	// 你的 ck.* 初始化代码放这里

	return ck
}


//
// call() 向服务器 srv 上的 rpcname 处理器
// 发送一个带参数 args 的 RPC，等待应答，
// 并把应答放在 reply 中。reply 参数应该是
// 一个指向应答结构体的指针。
//
// 返回值在服务器有应答时为 true，
// call() 无法联系到服务器时为 false。特别是，
// 只有 call() 返回 true 时 reply 的内容才有效。
//
// 你应该假定，如果服务器已死，call() 过一会儿
// 会返回一个错误。
// 不要自己实现超时机制。
//
// 在 client.go 和 server.go 中，请用 call() 发送所有 RPC。
// 请不要修改这个函数。
//
func call(srv string, rpcname string,
	args interface{}, reply interface{}) bool {
	c, errx := rpc.Dial("unix", srv)
	if errx != nil {
		return false
	}
	defer c.Close()

	err := c.Call(rpcname, args, reply)
	if err == nil {
		return true
	}

	fmt.Println(err)
	return false
}

//
// 从当前 primary 获取一个 key 的值；
// 如果该 key 从未被设置过，返回 ""。
// Get() 必须一直尝试，直到
// primary 用该值应答，或者
// primary 说该 key 不存在（从未被 Put() 过）。
//
func (ck *Clerk) Get(key string) string {

	// 你的代码放这里。

	return "???"
}

//
// 发送一个 Put 或 Append RPC
//
func (ck *Clerk) PutAppend(key string, value string, op string) {

	// 你的代码放这里。
}

//
// 让 primary 更新 key 的值。
// 必须一直尝试直到成功。
//
func (ck *Clerk) Put(key string, value string) {
	ck.PutAppend(key, value, "Put")
}

//
// 让 primary 向 key 的值追加内容。
// 必须一直尝试直到成功。
//
func (ck *Clerk) Append(key string, value string) {
	ck.PutAppend(key, value, "Append")
}
