package labrpc

//
// 基于channel的RPC,用于824实验。
// 允许测试断开RPC连接。
//
// 我们在评分时会使用最初的labrpc.go来测试你们的代码。
// 所以,虽然你们可以修改这段代码来帮助调试,但是
// 请在提交之前先用最初的版本测试一遍。
//
// 改编自Go的net/rpc/server.go。
//
// 发送gob编码后的值,以确保RPC中
// 不包含对程序对象的引用。
//
// net := MakeNetwork() -- 持有网络、客户端、服务器。
// end := net.MakeEnd(endname) -- 创建一个客户端端点,用于与一台服务器通信。
// net.AddServer(servername, server) -- 把命名服务器加入网络。
// net.DeleteServer(servername) -- 消除命名服务器。
// net.Connect(endname, servername) -- 把一个客户端连接到一台服务器。
// net.Enable(endname, enabled) -- 启用/禁用一个客户端。
// net.Reliable(bool) -- false表示丢弃/延迟消息
//
// end.Call("Raft.AppendEntries", &args, &reply) -- 发送一个RPC,等待回复。
// 其中"Raft"是被调用的服务器struct的名字。
// "AppendEntries"是被调用的方法的名字。
// 如果服务器执行了该请求且回复有效,Call()返回true。
// 如果网络丢失了请求或回复,
// 或者服务器宕机,Call()返回false。
// 同一个ClientEnd上同时有多个Call()在进行是可以的。
// 对Call()的并发调用可能以乱序的方式送达服务器,
// 因为网络可能会重排消息。
// Call()保证会返回(也许会有延迟),*除非*
// 服务器端的处理函数不返回。也就是说,
// 你不需要在Call()外面实现自己的超时机制。
// 服务器RPC处理函数必须把args和reply参数
// 声明为指针,使它们的类型与传给Call()的参数类型
// 完全一致。
//
// 创建一个服务器: srv := MakeServer()
// srv.AddService(svc) -- 一个服务器可以有多个服务,例如Raft和k/v
//   把srv传给net.AddServer()
//
// svc := MakeService(receiverObject) -- obj的方法将处理RPC
//   很类似于Go的rpcs.Register()
//   把svc传给srv.AddService()
//

import "encoding/gob"
import "bytes"
import "reflect"
import "sync"
import "log"
import "strings"
import "math/rand"
import "time"

// RPC请求消息
type reqMsg struct {
	endname  interface{}  	// 发送方ClientEnd的名字
	svcMeth  string       	// 例如"Raft.AppendEntries"
	argsType reflect.Type 	// 参数类型
	args     []byte     	// 请求参数
	replyCh  chan replyMsg  // 接收回复的通道
}

// RPC回复消息
type replyMsg struct {
	ok    bool
	reply []byte
}

// 端点
type ClientEnd struct {
	endname interface{} 	// 这个端点的名字
	ch      chan reqMsg 	// Network.endCh的副本
}

// 发送一个RPC,等待回复。
// 返回值表示是否成功;false表示
// 无法联系到服务器。
func (e *ClientEnd) Call(svcMeth string, args interface{}, reply interface{}) bool {
	req := reqMsg{}
	req.endname = e.endname
	req.svcMeth = svcMeth
	// 使用反射查找参数类型
	req.argsType = reflect.TypeOf(args)
	req.replyCh = make(chan replyMsg)

	// 序列化参数
	qb := new(bytes.Buffer)
	qe := gob.NewEncoder(qb)
	qe.Encode(args)
	req.args = qb.Bytes()

	// 发送请求
	e.ch <- req             // 引用Network.endCh，会在Network中得到处理

	rep := <-req.replyCh	// 获取回复,反序列化结果
	if rep.ok {
		rb := bytes.NewBuffer(rep.reply)
		rd := gob.NewDecoder(rb)
		if err := rd.Decode(reply); err != nil {
			log.Fatalf("ClientEnd.Call(): decode reply: %v\n", err)
		}
		return true
	} else {
		return false
	}
}

// 网络结构:模拟网络,记录一些网络上面的连接信息
type Network struct {
	mu             sync.Mutex
	reliable       bool		           // 标记网络是否可靠
	longDelays     bool                        // 在禁用的连接上发送时暂停很长时间
	longReordering bool                        // 随机的延迟回复
	ends           map[interface{}]*ClientEnd  // 端点,以名字为键
	enabled        map[interface{}]bool        // 判断是否还在存活在这个此网络上
	servers        map[interface{}]*Server     // 服务器,以名字为键（管理这个网络上面的全部服务器程序）
	connections    map[interface{}]interface{} // endname -> servername（客户端和服务器端的连接关系）
	endCh          chan reqMsg
}

// 创造模拟网络对象
func MakeNetwork() *Network {
	rn := &Network{}
	rn.reliable = true					// 默认网络是可靠的，不可靠只是在发生回应的时候随机延迟一段时间和随机放弃请求包
	rn.ends = map[interface{}]*ClientEnd{}			// 存在于这个网络的端点
	rn.enabled = map[interface{}]bool{}			// 以端点名字为键 ???
	rn.servers = map[interface{}]*Server{}			// 服务器,以名字为键 ??
	rn.connections = map[interface{}](interface{}){}	// 客户端和服务端之间的连接关系
	rn.endCh = make(chan reqMsg)				//

	// 用单个goroutine处理所有ClientEnd.Call()
	go func() {
		for xreq := range rn.endCh {
			go rn.ProcessReq(xreq)
		}
	}()

	return rn
}

func (rn *Network) Reliable(yes bool) {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	rn.reliable = yes
}

func (rn *Network) LongReordering(yes bool) {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	rn.longReordering = yes	// 有时长时间延迟回复
}

func (rn *Network) LongDelays(yes bool) {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	rn.longDelays = yes	// 在禁用的连接上发送时暂停很长时间
}

// 通过名字获取到配置信息
func (rn *Network) ReadEndnameInfo(endname interface{}) (enabled bool,
	servername interface{}, server *Server, reliable bool, longreordering bool,
) {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	enabled = rn.enabled[endname]
	servername = rn.connections[endname]
	if servername != nil {
		server = rn.servers[servername]
	}
	reliable = rn.reliable
	longreordering = rn.longReordering
	return
}

// 通过检索Network中的网络信息确定名字为endname的服务器是否还活着
func (rn *Network) IsServerDead(endname interface{}, servername interface{}, server *Server) bool {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	if rn.enabled[endname] == false || rn.servers[servername] != server {
		return true
	}
	return false
}

// 处理ClientEnd.Call(),每一个Call都在一个单独的goroutine中处理
func (rn *Network) ProcessReq(req reqMsg) {
	enabled, servername, server, reliable, longreordering := rn.ReadEndnameInfo(req.endname)

	if enabled && servername != nil && server != nil {
		if reliable == false {
			// 模拟延迟
			ms := (rand.Int() % 27)
			time.Sleep(time.Duration(ms) * time.Millisecond)
		}

		if reliable == false && (rand.Int()%1000) < 100 {
			// 丢弃该请求,如同超时一样返回
			req.replyCh <- replyMsg{false, nil}
			return
		}

		// 执行该请求(调用RPC处理函数)。
		// 在一个单独的线程中,这样我们就可以定期检查
		// 服务器是否已被杀死、该RPC是否应该得到
		// 一个失败回复。
		ech := make(chan replyMsg)
		go func() {
			r := server.dispatch(req)  // 分发请求
			ech <- r
		}()

		// 等待处理函数返回,
		// 但如果DeleteServer()已被调用就停止等待,
		// 并返回一个错误。
		var reply replyMsg
		replyOK := false
		serverDead := false
		for replyOK == false && serverDead == false {
			select {
			case reply = <-ech:		// 等待server.dispatch返回结果
				replyOK = true
			case <-time.After(100 * time.Millisecond):	// 等待超时
				serverDead = rn.IsServerDead(req.endname, servername, server)
			}
		}

		// 如果DeleteServer()已被调用,即
		// 服务器已被杀死,就不发送回复。这是为了避免
		// 这样一种情况:客户端得到了对一个Append的肯定回复,
		// 但服务器却把更新持久化进了
		// 旧的Persister中。config.go会小心地在替换Persister之前
		// 调用DeleteServer()。
		//
		// 如果DeleteServer()被调用就不响应回复，比如服务器已经被杀死。
		// 这是为了避免这样的一个情况：客户端获得对Append的肯定回复，但服务器持久更新进入老persister。 ？？？
		// config.go会很小心的在取代Persister之前调用DeleteServer()。
		serverDead = rn.IsServerDead(req.endname, servername, server)

		if replyOK == false || serverDead == true {
			// 我们等待期间服务器被杀死了;返回错误。
			req.replyCh <- replyMsg{false, nil}
		} else if reliable == false && (rand.Int()%1000) < 100 {
			// 丢弃这个回复,表现得好像超时了一样
			req.replyCh <- replyMsg{false, nil}
		} else if longreordering == true && rand.Intn(900) < 600 {
			// 把响应延迟一段时间
			ms := 200 + rand.Intn(1+rand.Intn(2000))
			time.Sleep(time.Duration(ms) * time.Millisecond)
			req.replyCh <- reply
		} else {
			req.replyCh <- reply
		}
	} else {
		// 模拟没有回复、最终超时。
		// 模拟没有回复和最终超时。
		ms := 0
		if rn.longDelays {
			// 让Raft测试检查leader不会
			// 同步地发送RPC。
			ms = (rand.Int() % 7000)
		} else {
			// 许多kv测试要求客户端以
			// 相当快的速度连续尝试每台服务器。
			ms = (rand.Int() % 100)
		}
		time.Sleep(time.Duration(ms) * time.Millisecond)
		req.replyCh <- replyMsg{false, nil}
	}

}

// 创建一个客户端端点。
// 启动负责监听和投递的线程。
// 创建一个客户端,开启“线程”监听和分发
func (rn *Network) MakeEnd(endname interface{}) *ClientEnd {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	if _, ok := rn.ends[endname]; ok {
		log.Fatalf("MakeEnd: %v already exists\n", endname)
	}

	e := &ClientEnd{}
	e.endname = endname
	e.ch = rn.endCh  	// 通过向e.ch发送消息就是往网络上面发送信息
	rn.ends[endname] = e
	rn.enabled[endname] = false
	rn.connections[endname] = nil

	return e
}

func (rn *Network) AddServer(servername interface{}, rs *Server) {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	rn.servers[servername] = rs  	// 添加服务器
}

func (rn *Network) DeleteServer(servername interface{}) {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	rn.servers[servername] = nil	// 删除服务器
}

// 把一个ClientEnd连接到一台服务器。
// 一个ClientEnd在其生命周期内只能连接一次。
// 客户端连接到服务器，客户端在自己的一个生命周期内只能连接一次
func (rn *Network) Connect(endname interface{}, servername interface{}) {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	rn.connections[endname] = servername	// key：客户端，value：服务器端
}

// 启用/禁用一个ClientEnd。
func (rn *Network) Enable(endname interface{}, enabled bool) {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	rn.enabled[endname] = enabled		// 使客户端存活或者消失在这个此网络上
}

// 获取一台服务器收到的RPC数量。
// 通过名字获取到Server，然后获取到rpc请求数量
func (rn *Network) GetCount(servername interface{}) int {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	svr := rn.servers[servername]
	return svr.GetCount()
}

//
// 服务器是一系列服务的集合,全部共享
// 同一个rpc分发器。这样例如Raft
// 和k/v服务器就可以监听同一个rpc端点。
//
// server是一系列服务器的集合，全部服务共享这同一个rpc分发器（rpc dispatcher）。
// 这样Raft和键值服务都可以监听同一个rpc端点。
type Server struct {
	mu       sync.Mutex
	services map[string]*Service 		// 这个Server下面提供的全部服务
	count    int 				// 进入的rpc请求数量
}

func MakeServer() *Server {
	rs := &Server{}
	rs.services = map[string]*Service{}
	return rs
}

func (rs *Server) AddService(svc *Service) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	rs.services[svc.name] = svc
}

func (rs *Server) dispatch(req reqMsg) replyMsg {
	rs.mu.Lock()

	rs.count += 1

	// 把Raft.AppendEntries拆分为服务名和方法名
	// 分离服务名字和方法
	dot := strings.LastIndex(req.svcMeth, ".")
	serviceName := req.svcMeth[:dot]
	methodName := req.svcMeth[dot+1:]

	// 通过服务方法需要服务
	service, ok := rs.services[serviceName]

	rs.mu.Unlock()

	if ok {
		return service.dispatch(methodName, req)	// 存在就调用服务处理
	} else {
		choices := []string{}
		for k, _ := range rs.services {
			choices = append(choices, k)
		}
		// log输出全部的服务名字，还有不支持的服务（现在的请求）
		log.Fatalf("labrpc.Server.dispatch(): unknown service %v in %v.%v; expecting one of %v\n",
			serviceName, serviceName, methodName, choices)
		return replyMsg{false, nil}
	}
}

func (rs *Server) GetCount() int {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.count
}

// 一个带有可以通过RPC调用的方法的对象。
// 一个服务器可以有不止一个Service。
// 带有方法的对象，可以通过rpc被调用，一个Server可以含有不知一个服务(Service)
type Service struct {
	name    string				// 服务的名字
	rcvr    reflect.Value			//
	typ     reflect.Type			//
	methods map[string]reflect.Method       // 方法的名字和方法的对应关系
}

func MakeService(rcvr interface{}) *Service {
	svc := &Service{}
	svc.typ = reflect.TypeOf(rcvr)
	svc.rcvr = reflect.ValueOf(rcvr)
	svc.name = reflect.Indirect(svc.rcvr).Type().Name()
	svc.methods = map[string]reflect.Method{}

	for m := 0; m < svc.typ.NumMethod(); m++ {
		method := svc.typ.Method(m)
		mtype := method.Type
		mname := method.Name

		//fmt.Printf("%v pp %v ni %v 1k %v 2k %v no %v\n", // 调试打印,已注释掉
		//	mname, method.PkgPath, mtype.NumIn(), mtype.In(1).Kind(), mtype.In(2).Kind(), mtype.NumOut()) // 方法签名信息,已注释掉

		if method.PkgPath != "" || // 首字母大写了吗?
			mtype.NumIn() != 3 ||
			//mtype.In(1).Kind() != reflect.Ptr || // 参数必须是指针,已注释掉
			mtype.In(2).Kind() != reflect.Ptr ||
			mtype.NumOut() != 0 {
			// 这个方法不适合做处理函数
			//fmt.Printf("bad method: %v\n", mname) // 打印不合适的方法,已注释掉
		} else {
			// 这个方法看起来像一个处理函数
			svc.methods[mname] = method
		}
	}

	return svc
}

func (svc *Service) dispatch(methname string, req reqMsg) replyMsg {
	//  根据方法名字，查找方法
	if method, ok := svc.methods[methname]; ok {
		// 准备一块空间用来读取参数。
		// 这个Value的类型将是指向req.argsType的指针。
		args := reflect.New(req.argsType)

		// 解码参数。
		ab := bytes.NewBuffer(req.args)
		ad := gob.NewDecoder(ab)
		ad.Decode(args.Interface())

		// 为回复分配空间。
		replyType := method.Type.In(2)
		replyType = replyType.Elem()
		replyv := reflect.New(replyType)

		// 调用该方法。
		function := method.Func
		function.Call([]reflect.Value{svc.rcvr, args.Elem(), replyv})

		// 编码回复。
		rb := new(bytes.Buffer)
		re := gob.NewEncoder(rb)
		re.EncodeValue(replyv)

		return replyMsg{true, rb.Bytes()}
	} else {
		choices := []string{}
		for k, _ := range svc.methods {
			choices = append(choices, k)
		}
		log.Fatalf("labrpc.Service.dispatch(): unknown method %v in %v; expecting one of %v\n",
			methname, req.svcMeth, choices)
		return replyMsg{false, nil}
	}
}
