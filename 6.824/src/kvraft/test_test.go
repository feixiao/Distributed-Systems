package raftkv

import "testing"
import "strconv"
import "time"
import "fmt"
import "math/rand"
import "log"
import "strings"
import "sync/atomic"

// 测试程序很宽容地允许解决方案在一秒内完成选举
//（远大于论文中 timeout 的范围）。
const electionTimeout = 1 * time.Second

func check(t *testing.T, ck *Clerk, key string, value string) {
	v := ck.Get(key)
	if v != value {
		t.Fatalf("Get(%v): expected:\n%v\nreceived:\n%v", key, value, v)
	}
}

// 客户端运行函数 f，然后发出自己已完成的信号
func run_client(t *testing.T, cfg *config, me int, ca chan bool, fn func(me int, ck *Clerk, t *testing.T)) {
	ok := false
	defer func() { ca <- ok }()
	ck := cfg.makeClient(cfg.All())
	fn(me, ck, t)
	ok = true
	cfg.deleteClient(ck)
}

// 生成 ncli 个客户端，并等待它们全部完成
func spawn_clients_and_wait(t *testing.T, cfg *config, ncli int, fn func(me int, ck *Clerk, t *testing.T)) {
	ca := make([]chan bool, ncli)
	for cli := 0; cli < ncli; cli++ {
		ca[cli] = make(chan bool)
		go run_client(t, cfg, cli, ca[cli], fn)
	}
	// log.Printf("spawn_clients_and_wait：等待客户端")
	for cli := 0; cli < ncli; cli++ {
		ok := <-ca[cli]
		// log.Printf("spawn_clients_and_wait：客户端 %d 已完成\n", cli)
		if ok == false {
			t.Fatalf("failure")
		}
	}
}

// 预测当旧值为 prev 时，Append(k, val) 的效果。
func NextValue(prev string, val string) string {
	return prev + val
}

// 检查针对某个特定客户端，一个值中是否包含所有已知的 append，
// 且顺序正确
func checkClntAppends(t *testing.T, clnt int, v string, count int) {
	lastoff := -1
	for j := 0; j < count; j++ {
		wanted := "x " + strconv.Itoa(clnt) + " " + strconv.Itoa(j) + " y"
		off := strings.Index(v, wanted)
		if off < 0 {
			t.Fatalf("%v missing element %v in Append result %v", clnt, wanted, v)
		}
		off1 := strings.LastIndex(v, wanted)
		if off1 != off {
			fmt.Printf("off1 %v off %v\n", off1, off)
			t.Fatalf("duplicate element %v in Append result", wanted)
		}
		if off <= lastoff {
			t.Fatalf("wrong order for element %v in Append result", wanted)
		}
		lastoff = off
	}
}

// 检查一个值中是否包含所有已知的 append，
// 且对每个并发客户端都保持顺序。
func checkConcurrentAppends(t *testing.T, v string, counts []int) {
	nclients := len(counts)
	for i := 0; i < nclients; i++ {
		lastoff := -1
		for j := 0; j < counts[i]; j++ {
			wanted := "x " + strconv.Itoa(i) + " " + strconv.Itoa(j) + " y"
			off := strings.Index(v, wanted)
			if off < 0 {
				t.Fatalf("%v missing element %v in Append result %v", i, wanted, v)
			}
			off1 := strings.LastIndex(v, wanted)
			if off1 != off {
				t.Fatalf("duplicate element %v in Append result", wanted)
			}
			if off <= lastoff {
				t.Fatalf("wrong order for element %v in Append result", wanted)
			}
			lastoff = off
		}
	}
}

// 定期对服务器重新分区
func partitioner(t *testing.T, cfg *config, ch chan bool, done *int32) {
	defer func() { ch <- true }()
	for atomic.LoadInt32(done) == 0 {
		a := make([]int, cfg.n)
		for i := 0; i < cfg.n; i++ {
			a[i] = (rand.Int() % 2)
		}
		pa := make([][]int, 2)
		for i := 0; i < 2; i++ {
			pa[i] = make([]int, 0)
			for j := 0; j < cfg.n; j++ {
				if a[j] == i {
					pa[i] = append(pa[i], j)
				}
			}
		}
		cfg.partition(pa[0], pa[1])
		time.Sleep(electionTimeout + time.Duration(rand.Int63()%200)*time.Millisecond)
	}
}

// 基本测试如下：一个或多个客户端在一段时间内向
// 一组服务器提交 Append/Get 操作。时间结束后，
// 测试检查对于某个特定 key，所有追加的值是否都存在
// 且顺序正确。如果设置了 unreliable，RPC 可能会失败。
// 如果设置了 crash，服务器会在时间结束后崩溃并重启。
// 如果设置了 partitions，测试会在客户端和服务器运行的
// 同时并发地重新分区网络。
// 如果 maxraftstate 是正数，Raft 状态的大小（即日志大小）
// 不应超过 2*maxraftstate。
func GenericTest(t *testing.T, tag string, nclients int, unreliable bool, crash bool, partitions bool, maxraftstate int) {
	const nservers = 5
	cfg := make_config(t, tag, nservers, unreliable, maxraftstate)
	defer cfg.cleanup()

	ck := cfg.makeClient(cfg.All())

	done_partitioner := int32(0)
	done_clients := int32(0)
	ch_partitioner := make(chan bool)
	clnts := make([]chan int, nclients)
	for i := 0; i < nclients; i++ {
		clnts[i] = make(chan int)
	}
	for i := 0; i < 3; i++ {
		// log.Printf("第 %v 轮迭代\n", i)
		atomic.StoreInt32(&done_clients, 0)
		atomic.StoreInt32(&done_partitioner, 0)
		go spawn_clients_and_wait(t, cfg, nclients, func(cli int, myck *Clerk, t *testing.T) {
			j := 0
			defer func() {
				clnts[cli] <- j
			}()
			last := ""
			key := strconv.Itoa(cli)
			myck.Put(key, last)
			for atomic.LoadInt32(&done_clients) == 0 {
				if (rand.Int() % 1000) < 500 {
					nv := "x " + strconv.Itoa(cli) + " " + strconv.Itoa(j) + " y"
					// log.Printf("%d：客户端新的 append %v\n", cli, nv)
					myck.Append(key, nv)
					last = NextValue(last, nv)
					j++
				} else {
					// log.Printf("%d：客户端新的 get %v\n", cli, key)
					v := myck.Get(key)
					if v != last {
						log.Fatalf("get wrong value, key %v, wanted:\n%v\n, got\n%v\n", key, last, v)
					}
				}
			}
		})

		if partitions {
			// 允许客户端先执行一些不受打扰的操作
			time.Sleep(1 * time.Second)
			go partitioner(t, cfg, ch_partitioner, &done_partitioner)
		}
		time.Sleep(5 * time.Second)

		atomic.StoreInt32(&done_clients, 1)     // 告诉客户端退出
		atomic.StoreInt32(&done_partitioner, 1) // 告诉分区器退出

		if partitions {
			// log.Printf("等待分区器\n")
			<-ch_partitioner
			// 重新连接网络并提交一个请求。某个客户端可能
			// 已经在少数派中提交了一个请求。那个请求
			// 会一直不返回，直到该服务器发现
			// 一个新的任期已经开始。
			cfg.ConnectAll()
			// 等一会儿，以便产生一个新的任期
			time.Sleep(electionTimeout)
		}

		if crash {
			// log.Printf("关闭服务器\n")
			for i := 0; i < nservers; i++ {
				cfg.ShutdownServer(i)
			}
			// 等一会儿让服务器完成关闭，因为
			// shutdown 并不是真正的崩溃，也不是瞬时的
			time.Sleep(electionTimeout)
			// log.Printf("重启服务器\n")
			// 让所有服务器崩溃并重新启动
			for i := 0; i < nservers; i++ {
				cfg.StartServer(i)
			}
			cfg.ConnectAll()
		}

		// log.Printf("等待客户端\n")
		for i := 0; i < nclients; i++ {
			// log.Printf("从客户端 %d 读取\n", i)
			j := <-clnts[i]
			if j < 10 {
				log.Printf("Warning: client %d managed to perform only %d put operations in 1 sec?\n", i, j)
			}
			key := strconv.Itoa(i)
			// log.Printf("检查 %v，客户端 %d\n", j, i)
			v := ck.Get(key)
			checkClntAppends(t, i, v, j)
		}

		if maxraftstate > 0 {
			// 在服务器已处理完所有客户端请求
			// 并且有足够时间做快照之后，检查最大值
			if cfg.LogSize() > 2*maxraftstate {
				t.Fatalf("logs were not trimmed (%v > 2*%v)", cfg.LogSize(), maxraftstate)
			}
		}
	}

	fmt.Printf("  ... Passed\n")
}

func TestBasic(t *testing.T) {
	fmt.Printf("Test: One client ...\n")
	GenericTest(t, "basic", 1, false, false, false, -1)
}

func TestConcurrent(t *testing.T) {
	fmt.Printf("Test: concurrent clients ...\n")
	GenericTest(t, "concur", 5, false, false, false, -1)
}

func TestUnreliable(t *testing.T) {
	fmt.Printf("Test: unreliable ...\n")
	GenericTest(t, "unreliable", 5, true, false, false, -1)
}

func TestUnreliableOneKey(t *testing.T) {
	const nservers = 3
	cfg := make_config(t, "onekey", nservers, true, -1)
	defer cfg.cleanup()

	ck := cfg.makeClient(cfg.All())

	fmt.Printf("Test: Concurrent Append to same key, unreliable ...\n")

	ck.Put("k", "")

	const nclient = 5
	const upto = 10
	spawn_clients_and_wait(t, cfg, nclient, func(me int, myck *Clerk, t *testing.T) {
		n := 0
		for n < upto {
			myck.Append("k", "x "+strconv.Itoa(me)+" "+strconv.Itoa(n)+" y")
			n++
		}
	})

	var counts []int
	for i := 0; i < nclient; i++ {
		counts = append(counts, upto)
	}

	vx := ck.Get("k")
	checkConcurrentAppends(t, vx, counts)

	fmt.Printf("  ... Passed\n")
}

// 在少数派分区中提交一个请求，并检查该请求
// 在分区恢复之前不会成功。原网络中的 leader
// 会落入少数派分区。
func TestOnePartition(t *testing.T) {
	const nservers = 5
	cfg := make_config(t, "partition", nservers, false, -1)
	defer cfg.cleanup()
	ck := cfg.makeClient(cfg.All())

	ck.Put("1", "13")

	fmt.Printf("Test: Progress in majority ...\n")

	p1, p2 := cfg.make_partition()
	cfg.partition(p1, p2)

	ckp1 := cfg.makeClient(p1)  // 把 ckp1 连接到 p1
	ckp2a := cfg.makeClient(p2) // 把 ckp2a 连接到 p2
	ckp2b := cfg.makeClient(p2) // 把 ckp2b 连接到 p2

	ckp1.Put("1", "14")
	check(t, ckp1, "1", "14")

	fmt.Printf("  ... Passed\n")

	done0 := make(chan bool)
	done1 := make(chan bool)

	fmt.Printf("Test: No progress in minority ...\n")
	go func() {
		ckp2a.Put("1", "15")
		done0 <- true
	}()
	go func() {
		ckp2b.Get("1") // p2 中的另一个 clerk
		done1 <- true
	}()

	select {
	case <-done0:
		t.Fatalf("Put in minority completed")
	case <-done1:
		t.Fatalf("Get in minority completed")
	case <-time.After(time.Second):
	}

	check(t, ckp1, "1", "14")
	ckp1.Put("1", "16")
	check(t, ckp1, "1", "16")

	fmt.Printf("  ... Passed\n")

	fmt.Printf("Test: Completion after heal ...\n")

	cfg.ConnectAll()
	cfg.ConnectClient(ckp2a, cfg.All())
	cfg.ConnectClient(ckp2b, cfg.All())

	time.Sleep(electionTimeout)

	select {
	case <-done0:
	case <-time.After(30 * 100 * time.Millisecond):
		t.Fatalf("Put did not complete")
	}

	select {
	case <-done1:
	case <-time.After(30 * 100 * time.Millisecond):
		t.Fatalf("Get did not complete")
	default:
	}

	check(t, ck, "1", "15")

	fmt.Printf("  ... Passed\n")
}

func TestManyPartitionsOneClient(t *testing.T) {
	fmt.Printf("Test: many partitions ...\n")
	GenericTest(t, "manypartitions", 1, false, false, true, -1)
}

func TestManyPartitionsManyClients(t *testing.T) {
	fmt.Printf("Test: many partitions, many clients ...\n")
	GenericTest(t, "manypartitionsclnts", 5, false, false, true, -1)
}

func TestPersistOneClient(t *testing.T) {
	fmt.Printf("Test: persistence with one client ...\n")
	GenericTest(t, "persistone", 1, false, true, false, -1)
}

func TestPersistConcurrent(t *testing.T) {
	fmt.Printf("Test: persistence with concurrent clients ...\n")
	GenericTest(t, "persistconcur", 5, false, true, false, -1)
}

func TestPersistConcurrentUnreliable(t *testing.T) {
	fmt.Printf("Test: persistence with concurrent clients, unreliable ...\n")
	GenericTest(t, "persistconcurunreliable", 5, true, true, false, -1)
}

func TestPersistPartition(t *testing.T) {
	fmt.Printf("Test: persistence with concurrent clients and repartitioning servers...\n")
	GenericTest(t, "persistpart", 5, false, true, true, -1)
}

func TestPersistPartitionUnreliable(t *testing.T) {
	fmt.Printf("Test: persistence with concurrent clients and repartitioning servers, unreliable...\n")
	GenericTest(t, "persistpartunreliable", 5, true, true, true, -1)
}

//
// 如果一个服务器落后了，之后重新加入，
// 它能否通过使用 InstallSnapshot RPC 来恢复？
// 同时检查即使少数派没有响应，
// 多数派也会丢弃已提交的日志条目。
//
func TestSnapshotRPC(t *testing.T) {
	const nservers = 3
	maxraftstate := 1000
	cfg := make_config(t, "snapshotrpc", nservers, false, maxraftstate)
	defer cfg.cleanup()

	ck := cfg.makeClient(cfg.All())

	fmt.Printf("Test: InstallSnapshot RPC ...\n")

	ck.Put("a", "A")
	check(t, ck, "a", "A")

	// 向多数派分区做一批 put。
	cfg.partition([]int{0, 1}, []int{2})
	{
		ck1 := cfg.makeClient([]int{0, 1})
		for i := 0; i < 50; i++ {
			ck1.Put(strconv.Itoa(i), strconv.Itoa(i))
		}
		time.Sleep(electionTimeout)
		ck1.Put("b", "B")
	}

	// 检查多数派分区已经丢弃了
	// 大部分日志条目。
	if cfg.LogSize() > 2*maxraftstate {
		t.Fatalf("logs were not trimmed (%v > 2*%v)", cfg.LogSize(), maxraftstate)
	}

	// 现在构造一个需要那个落后服务器
	// 参与才能形成多数派的组，这样它就必须追赶。
	cfg.partition([]int{0, 2}, []int{1})
	{
		ck1 := cfg.makeClient([]int{0, 2})
		ck1.Put("c", "C")
		ck1.Put("d", "D")
		check(t, ck1, "a", "A")
		check(t, ck1, "b", "B")
		check(t, ck1, "1", "1")
		check(t, ck1, "49", "49")
	}

	// 现在让所有服务器都在同一组
	cfg.partition([]int{0, 1, 2}, []int{})

	ck.Put("e", "E")
	check(t, ck, "c", "C")
	check(t, ck, "e", "E")
	check(t, ck, "1", "1")

	fmt.Printf("  ... Passed\n")
}

func TestSnapshotRecover(t *testing.T) {
	fmt.Printf("Test: persistence with one client and snapshots ...\n")
	GenericTest(t, "snapshot", 1, false, true, false, 1000)
}

func TestSnapshotRecoverManyClients(t *testing.T) {
	fmt.Printf("Test: persistence with several clients and snapshots ...\n")
	GenericTest(t, "snapshotunreliable", 20, false, true, false, 1000)
}

func TestSnapshotUnreliable(t *testing.T) {
	fmt.Printf("Test: persistence with several clients, snapshots, unreliable ...\n")
	GenericTest(t, "snapshotunreliable", 5, true, false, false, 1000)
}

func TestSnapshotUnreliableRecover(t *testing.T) {
	fmt.Printf("Test: persistence with several clients, failures, and snapshots, unreliable ...\n")
	GenericTest(t, "snapshotunreliablecrash", 5, true, true, false, 1000)
}

func TestSnapshotUnreliableRecoverConcurrentPartition(t *testing.T) {
	fmt.Printf("Test: persistence with several clients, failures, and snapshots, unreliable and partitions ...\n")
	GenericTest(t, "snapshotunreliableconcurpartitions", 5, true, true, true, 1000)
}
