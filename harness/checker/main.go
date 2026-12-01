// Command checker scores the completeness of the Go distributed-systems
// ecosystem summary (docs/go-ecosystem.md).
//
// An entry counts as "covered" when the document has a level-3 section whose
// heading mentions the entry (or one of its aliases) and whose body contains
// at least minRunes non-whitespace characters — i.e. a real description, not
// a bare name.
//
// Output:
//
//	METRIC coverage=<covered>   primary (out of len(checklist) entries)
//	METRIC total=<N>            secondary
//	METRIC words=<non-ws runes> secondary
//
// plus one human-readable line per uncovered entry. Always exits 0 on a
// successful run, regardless of the measured coverage.
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode"
)

type entry struct {
	name     string   // canonical display name
	aliases  []string // matched case-insensitively inside a "### " heading
	minRunes int      // body must contain at least this many non-whitespace runes
}

var checklist = []entry{
	// 共识与 KV 存储
	{"etcd", []string{"etcd"}, 40},
	{"Consul", []string{"consul"}, 40},
	{"ZooKeeper", []string{"zookeeper"}, 40},
	{"CockroachDB", []string{"cockroachdb"}, 40},
	{"TiDB", []string{"tidb"}, 40},
	{"FoundationDB", []string{"foundationdb", "fdb-go"}, 40},
	{"Cassandra", []string{"cassandra", "gocql"}, 40},
	{"MongoDB", []string{"mongodb"}, 40},
	{"Vitess", []string{"vitess"}, 40},
	{"Dgraph", []string{"dgraph", "dgo"}, 40},
	{"TiKV", []string{"tikv"}, 40},
	{"DynamoDB", []string{"dynamodb"}, 40},
	{"Elasticsearch", []string{"elasticsearch", "opensearch", "olivere/elastic"}, 40},
	{"MinIO", []string{"minio"}, 40},
	{"ClickHouse", []string{"clickhouse"}, 40},
	{"SeaweedFS", []string{"seaweedfs"}, 40},
	{"IPFS (Kubo)", []string{"ipfs", "kubo"}, 40},
	{"Ceph", []string{"ceph"}, 40},
	{"ScyllaDB", []string{"scylladb", "scylla"}, 40},
	{"YugabyteDB", []string{"yugabytedb", "yugabyte"}, 40},
	{"Milvus", []string{"milvus"}, 40},
	{"DTM", []string{"dtm"}, 40},
	{"Seata-go", []string{"seata-go", "seata"}, 40},
	{"HashiCorp Vault", []string{"vault"}, 40},

	// 共识协议库
	{"go-raft", []string{"etcd.io/raft", "go-raft"}, 40},
	{"hashicorp/raft", []string{"hashicorp/raft"}, 40},
	{"CometBFT", []string{"cometbft", "tendermint"}, 40},
	{"Dragonboat", []string{"dragonboat"}, 40},

	// 区块链
	{"Hyperledger Fabric", []string{"hyperledger", "fabric-gateway"}, 40},

	// 编排与服务发现
	{"Kubernetes", []string{"kubernetes", "k8s", "client-go", "controller-runtime"}, 40},
	{"Memberlist (gossip)", []string{"memberlist", "gossip"}, 40},
	{"Nacos", []string{"nacos"}, 40},
	{"Envoy xDS", []string{"go-control-plane", "envoy"}, 40},
	{"Istio", []string{"istio"}, 40},
	{"k3s", []string{"k3s"}, 40},
	{"HashiCorp Nomad", []string{"nomad"}, 40},
	{"Temporal", []string{"temporal"}, 40},
	{"Dapr", []string{"dapr"}, 40},
	{"Cilium", []string{"cilium"}, 40},
	{"Traefik", []string{"traefik"}, 40},
	{"Linkerd", []string{"linkerd"}, 40},

	// P2P
	{"libp2p", []string{"libp2p"}, 40},

	// 分布式缓存
	{"Memcached", []string{"memcached", "gomemcache"}, 40},
	{"Redis", []string{"redis"}, 40},
	{"groupcache", []string{"groupcache"}, 40},
	{"Redsync", []string{"redsync"}, 40},

	// 消息队列 / 流
	{"NATS", []string{"nats.go", "nats"}, 40},
	{"NATS JetStream", []string{"jetstream"}, 40},
	{"Kafka", []string{"kafka", "sarama", "kafka-go", "franz-go"}, 40},
	{"RabbitMQ", []string{"rabbitmq", "amqp091-go", "streadway/amqp"}, 40},
	{"AMQP 1.0", []string{"amqp 1.0", "amqp1.0", "go-amqp"}, 40},
	{"ActiveMQ", []string{"activemq"}, 40},
	{"Apache Pulsar", []string{"pulsar"}, 40},
	{"Redis Streams", []string{"redis streams"}, 40},
	{"MQTT", []string{"mqtt", "paho.mqtt.golang"}, 40},
	{"ZeroMQ", []string{"zeromq", "pebbe/zmq4"}, 40},
	{"Amazon SQS", []string{"sqs", "amazon sqs"}, 40},
	{"Amazon Kinesis", []string{"kinesis"}, 40},
	{"Apache RocketMQ", []string{"rocketmq"}, 40},
	{"Redpanda", []string{"redpanda"}, 40},
	{"IBM MQ", []string{"ibm mq", "ibmmq"}, 40},
	{"Benthos", []string{"benthos", "redpanda connect"}, 40},
	{"NSQ", []string{"nsq", "go-nsq"}, 40},
	{"Watermill", []string{"watermill"}, 40},
	{"Google Cloud Pub/Sub", []string{"google cloud pub/sub", "gcp pub/sub"}, 40},
	{"Centrifugo", []string{"centrifugo"}, 40},
	{"Azure Service Bus", []string{"azure service bus", "azservicebus"}, 40},
	{"Amazon SNS", []string{"amazon sns", "sns"}, 40},

	// RPC 与微服务
	{"gRPC", []string{"grpc"}, 40},
	{"Dubbo-Go", []string{"dubbo"}, 40},
	{"Apache Thrift", []string{"thrift"}, 40},
	{"go-micro", []string{"go-micro"}, 40},
	{"ConnectRPC", []string{"connectrpc"}, 40},
	{"CloudWeGo Kitex", []string{"kitex"}, 40},
	{"Kratos", []string{"kratos"}, 40},
	{"go-zero", []string{"go-zero"}, 40},

	// 任务队列
	{"asynq", []string{"asynq"}, 40},
	{"River", []string{"river"}, 40},
	{"Machinery", []string{"machinery"}, 40},

	// 可观测性
	{"Prometheus", []string{"prometheus"}, 40},
	{"VictoriaMetrics", []string{"victoriametrics"}, 40},
	{"OpenTelemetry", []string{"opentelemetry", "otel-go"}, 40},
	{"OpenTracing", []string{"opentracing"}, 40},
	{"Grafana", []string{"grafana"}, 40},
	{"Jaeger", []string{"jaeger"}, 40},
	{"Zipkin", []string{"zipkin"}, 40},
	{"Grafana Loki", []string{"loki"}, 40},
	{"InfluxDB", []string{"influxdb"}, 40},
	{"Grafana Tempo", []string{"tempo"}, 40},
	{"Grafana Pyroscope", []string{"pyroscope"}, 40},
	{"OpenTelemetry Collector", []string{"opentelemetry collector", "otel collector"}, 40},
	{"Sentry", []string{"sentry"}, 40},
}

func main() {
	docPath := flag.String("doc", "docs/go-ecosystem.md", "path to the summary document")
	flag.Parse()

	data, err := os.ReadFile(*docPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "checker: cannot read %s: %v\n", *docPath, err)
		os.Exit(1)
	}
	lines := strings.Split(string(data), "\n")

	// Collect level-3 section bodies keyed by lowercased heading text.
	sections := map[string]int{} // heading -> non-ws rune count of body
	heading := ""
	body := 0
	totalWords := 0
	for _, ln := range lines {
		for _, r := range ln {
			if !unicode.IsSpace(r) {
				totalWords++
			}
		}
		trimmed := strings.TrimLeft(ln, " ")
		if strings.HasPrefix(trimmed, "#") {
			level := 0
			for _, r := range trimmed {
				if r == '#' {
					level++
					continue
				}
				break
			}
			// A heading at level <= 3 closes the current section.
			if level <= 3 && heading != "" {
				sections[heading] = body
			}
			if level == 3 {
				heading = strings.ToLower(strings.TrimSpace(strings.TrimLeft(trimmed, "#")))
				body = 0
			} else {
				heading = "" // top-level / level-2 heading: nothing open
			}
			continue
		}
		if heading != "" {
			for _, r := range ln {
				if !unicode.IsSpace(r) {
					body++
				}
			}
		}
	}
	if heading != "" {
		sections[heading] = body
	}

	// Match each checklist entry to a distinct qualifying section (1-to-1),
	// preferring exact heading matches first, then longest-alias matches so
	// specific entries (e.g. "Redis Streams", "Grafana Loki") claim their own
	// sections before shorter prefixes ("Redis", "Grafana").
	headings := make([]string, 0, len(sections))
	for h := range sections {
		headings = append(headings, h)
	}
	sort.Strings(headings)

	used := make(map[string]bool, len(sections))
	matched := make([]bool, len(checklist))

	// Pass 1: exact heading match against canonical name or any alias.
	for i, e := range checklist {
		for _, h := range headings {
			if used[h] || sections[h] < e.minRunes {
				continue
			}
			if h == strings.ToLower(e.name) {
				used[h] = true
				matched[i] = true
				break
			}
			for _, a := range e.aliases {
				if h == strings.ToLower(a) {
					used[h] = true
					matched[i] = true
					break
				}
			}
			if matched[i] {
				break
			}
		}
	}

	// Pass 2: substring alias match, longest alias first.
	order := make([]int, 0, len(checklist))
	for i := range checklist {
		if !matched[i] {
			order = append(order, i)
		}
	}
	maxAliasLen := func(e entry) int {
		m := 0
		for _, a := range e.aliases {
			if len(a) > m {
				m = len(a)
			}
		}
		return m
	}
	sort.SliceStable(order, func(a, b int) bool {
		return maxAliasLen(checklist[order[a]]) > maxAliasLen(checklist[order[b]])
	})
	for _, i := range order {
		e := checklist[i]
		for _, h := range headings {
			if used[h] || sections[h] < e.minRunes {
				continue
			}
			for _, a := range e.aliases {
				if strings.Contains(h, strings.ToLower(a)) {
					used[h] = true
					matched[i] = true
					break
				}
			}
			if matched[i] {
				break
			}
		}
	}

	covered := 0
	for i, e := range checklist {
		if matched[i] {
			covered++
		} else {
			fmt.Printf("uncovered: %s (aliases: %s)\n", e.name, strings.Join(e.aliases, ", "))
		}
	}

	fmt.Printf("METRIC coverage=%d\n", covered)
	fmt.Printf("METRIC total=%d\n", len(checklist))
	fmt.Printf("METRIC words=%d\n", totalWords)
}
