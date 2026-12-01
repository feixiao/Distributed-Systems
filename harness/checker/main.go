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

	// 共识协议库
	{"go-raft", []string{"etcd.io/raft", "go-raft"}, 40},
	{"hashicorp/raft", []string{"hashicorp/raft"}, 40},
	{"CometBFT", []string{"cometbft", "tendermint"}, 40},

	// 编排与服务发现
	{"Kubernetes", []string{"kubernetes", "k8s", "client-go", "controller-runtime"}, 40},
	{"Memberlist (gossip)", []string{"memberlist", "gossip"}, 40},
	{"Nacos", []string{"nacos"}, 40},
	{"Envoy xDS", []string{"go-control-plane", "envoy"}, 40},
	{"Istio", []string{"istio"}, 40},

	// P2P
	{"libp2p", []string{"libp2p"}, 40},

	// 分布式缓存
	{"Memcached", []string{"memcached", "gomemcache"}, 40},

	// 消息队列 / 流
	{"NATS", []string{"nats.go", "nats"}, 40},
	{"NATS JetStream", []string{"jetstream"}, 40},
	{"Kafka", []string{"kafka", "sarama", "kafka-go"}, 40},
	{"RabbitMQ", []string{"rabbitmq", "amqp091-go", "streadway/amqp"}, 40},
	{"Apache Pulsar", []string{"pulsar"}, 40},
	{"Redis Streams", []string{"redis"}, 40},
	{"MQTT", []string{"mqtt", "paho.mqtt.golang"}, 40},
	{"ZeroMQ", []string{"zeromq", "pebble"}, 40},
	{"Amazon SQS", []string{"sqs", "amazon sqs"}, 40},
	{"Amazon Kinesis", []string{"kinesis"}, 40},
	{"Apache RocketMQ", []string{"rocketmq"}, 40},
	{"Redpanda", []string{"redpanda"}, 40},
	{"IBM MQ", []string{"ibm mq", "ibmmq"}, 40},
	{"Benthos", []string{"benthos"}, 40},

	// RPC 与微服务
	{"gRPC", []string{"grpc"}, 40},
	{"Dubbo-Go", []string{"dubbo"}, 40},
	{"Apache Thrift", []string{"thrift"}, 40},

	// 任务队列
	{"asynq", []string{"asynq"}, 40},
	{"River", []string{"river"}, 40},
	{"Machinery", []string{"machinery"}, 40},

	// 可观测性
	{"Prometheus", []string{"prometheus"}, 40},
	{"VictoriaMetrics", []string{"victoriametrics"}, 40},
	{"OpenTelemetry", []string{"opentelemetry", "otel-go"}, 40},
	{"Jaeger", []string{"jaeger"}, 40},
	{"Zipkin", []string{"zipkin"}, 40},
	{"Grafana Loki", []string{"loki"}, 40},
	{"InfluxDB", []string{"influxdb"}, 40},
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

	covered := 0
	for _, e := range checklist {
		found := false
		for h, n := range sections {
			if n < e.minRunes {
				continue
			}
			for _, a := range e.aliases {
				if strings.Contains(h, strings.ToLower(a)) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if found {
			covered++
		} else {
			fmt.Printf("uncovered: %s (aliases: %s)\n", e.name, strings.Join(e.aliases, ", "))
		}
	}

	fmt.Printf("METRIC coverage=%d\n", covered)
	fmt.Printf("METRIC total=%d\n", len(checklist))
	fmt.Printf("METRIC words=%d\n", totalWords)
}
