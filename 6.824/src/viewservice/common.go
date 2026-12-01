package viewservice

import "time"

//
// 这是一个用于简单主/备份（p/b）系统的
// 非复制视图服务。
//
// 视图服务会经历一系列带编号的
// 视图（view），每个视图有一个 primary，（如果可能的话）
// 还有一个 backup。一个视图由视图编号以及
// 该视图的 primary 和 backup p/b 服务器的 host:port 组成。
//
// 一个视图中的 primary 总是上一个视图的
// primary 或 backup（以保证
// p/b 服务的状态得以保存）。
//
// 每个 p/b 服务器应该每 PingInterval 发送一次 Ping RPC。
// 视图服务器用对当前视图的描述来应答。这些 Ping
// 让视图服务器知道该 p/b 服务器仍然存活，
// 告知该 p/b 服务器当前视图，
// 并告知视图服务器该 p/b 服务器所知道的最近视图。
//
// 当视图服务器有一段时间没有收到
// primary 或 backup 的 ping，或者原本没有 backup
// 而有新服务器开始 Ping 时，它就进入新视图。
//
// 在收到当前视图的 primary 确认它正在当前视图
// 运行之前，视图服务器不会进入新视图。这有助于
// 确保同一时刻至多只有一个 p/b primary 在运行。
//

type View struct {
	Viewnum uint
	Primary string
	Backup  string
}

// 客户端应该以这个频率发送 Ping RPC，
// 以告诉 viewservice 客户端仍然存活。
const PingInterval = time.Millisecond * 100

// 如果一个客户端连续错过这么多
// 次 Ping RPC，viewserver 就宣布它死亡。
const DeadPings = 5

//
// Ping()：由 primary/backup 服务器调用，
// 以告诉视图服务自己仍然存活，
// 表明该 p/b 服务器是否已看到最新视图，
// 并让该 p/b 服务器了解到最新视图。
//
// 如果 Viewnum 为零，表示调用方在发出信号说它存活，
// 如果需要的话可以成为 backup。
//

type PingArgs struct {
	Me      string // "host:port"
	Viewnum uint   // 调用方认为的当前视图编号
}

type PingReply struct {
	View View
}

//
// Get()：获取当前视图，但不表示
// 想成为服务器。主要用于 p/b 服务的
// 客户端，以及用于测试。
//

type GetArgs struct {
}

type GetReply struct {
	View View
}
