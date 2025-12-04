package main

import (
    "bytes"
    "encoding/json"
    "flag"
    "fmt"
    "io"
    "log"
    "math/rand"
    "net/http"
    "os"
    "os/exec"
    "os/signal"
    "strconv"
    "sync"
    "syscall"
    "time"
)

var (
    controllerAddr = flag.String("controller", "http://127.0.0.1:8080", "controller address")
    port = flag.Int("port", 9001, "agent listen port")
    nodeID = flag.String("node", "node-1", "node id")
)

type Replica struct {
    ID string `json:"replica_id"`
    PID int `json:"pid"`
    Port int `json:"port"`
    StartedAt time.Time `json:"started_at"`
    State string `json:"state"` // running|stopped|error
}

var (
    replicas = make(map[string]*Replica)
    repMu sync.Mutex
)

func main() {
    flag.Parse()
    rand.Seed(time.Now().UnixNano())

    mux := http.NewServeMux()
    mux.HandleFunc("/agent/register", handleRegister)
    mux.HandleFunc("/agent/exec", handleExec)
    mux.HandleFunc("/agent/replicas", handleReplicas)

    srv := &http.Server{Addr: ":" + strconv.Itoa(*port), Handler: mux}

    go func() {
        log.Printf("agent %s listening on :%d", *nodeID, *port)
        if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
            log.Fatalf("agent listen failed: %v", err)
        }
    }()

    // register on start
    register()

    // graceful shutdown
    sig := make(chan os.Signal, 1)
    signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
    <-sig
    log.Println("agent shutting down")
    srv.Close()
}

func handleRegister(w http.ResponseWriter, r *http.Request) {
    w.WriteHeader(200)
    w.Write([]byte("ok"))
}

func handleReplicas(w http.ResponseWriter, r *http.Request) {
    repMu.Lock()
    defer repMu.Unlock()
    list := make([]*Replica,0, len(replicas))
    for _, v := range replicas {
        list = append(list, v)
    }
    b, _ := json.Marshal(list)
    w.Write(b)
}

func handleExec(w http.ResponseWriter, r *http.Request) {
    // body: { action: "start"|"stop", service, replica_id }
    var req struct{
        Action string `json:"action"`
        Service string `json:"service"`
        ReplicaID string `json:"replica_id"`
        Args []string `json:"args"`
    }
    b, _ := io.ReadAll(r.Body)
    json.Unmarshal(b, &req)

    switch req.Action {
    case "start":
        rep := startReplica(req.ReplicaID, req.Args)
        resp, _ := json.Marshal(rep)
        w.Write(resp)
    case "stop":
        stopReplica(req.ReplicaID)
        w.Write([]byte(`{"status":"stopped"}`))
    default:
        w.WriteHeader(400)
        w.Write([]byte("unknown action"))
    }
}

func register() {
    // simple register: POST /nodes/register with node info
    info := map[string]string{"node_id": *nodeID, "addr": fmt.Sprintf("127.0.0.1:%d", *port)}
    b, _ := json.Marshal(info)
    resp, err := http.Post(*controllerAddr+"/nodes/register", "application/json", bytes.NewReader(b))
    if err != nil {
        log.Printf("register failed: %v", err)
        return
    }
    defer resp.Body.Close()
    log.Println("registered to controller")
}

func startReplica(replicaID string, args []string) *Replica {
    repMu.Lock()
    defer repMu.Unlock()
    // choose random port
    p := 8000 + rand.Intn(1000)
    // payload binary should be in ./bin/payload (relative) or in PATH
    cmd := exec.Command("./bin/payload", "--port", strconv.Itoa(p), "--workload", "demo")
    cmd.Stdout = nil
    cmd.Stderr = nil
    if err := cmd.Start(); err != nil {
        log.Printf("failed to start payload: %v", err)
        return &Replica{ID: replicaID, PID: 0, Port: p, StartedAt: time.Now(), State: "error"}
    }
    r := &Replica{ID: replicaID, PID: cmd.Process.Pid, Port: p, StartedAt: time.Now(), State: "running"}
    replicas[replicaID] = r

    // monitor
    go func(c *exec.Cmd, rid string) {
        err := c.Wait()
        repMu.Lock()
        defer repMu.Unlock()
        if err != nil {
            if replicas[rid] != nil {
                replicas[rid].State = "stopped"
            }
            log.Printf("replica %s exited: %v", rid, err)
        } else {
            if replicas[rid] != nil {
                replicas[rid].State = "stopped"
            }
            log.Printf("replica %s exited", rid)
        }
    }(cmd, replicaID)

    return r
}

func stopReplica(replicaID string) {
    repMu.Lock()
    r, ok := replicas[replicaID]
    repMu.Unlock()
    if !ok { return }
    // send SIGTERM
    proc, err := os.FindProcess(r.PID)
    if err == nil {
        proc.Signal(syscall.SIGTERM)
    }
}
