package main

import (
    "bytes"
    "encoding/json"
    "fmt"
    "io"
    "log"
    "math/rand"
    "net/http"
    "time"
    "sync"
)

var (
    listen = ":8080"
)

type Node struct {
    ID string `json:"id"`
    Addr string `json:"addr"`
    LastSeen time.Time `json:"last_seen"`
}

type ReplicaInfo struct {
    ReplicaID string `json:"replica_id"`
    PID int `json:"pid"`
    Port int `json:"port"`
    StartedAt time.Time `json:"started_at"`
    State string `json:"state"`
}

type Service struct {
    Name string `json:"name"`
    Desired int `json:"desired_replicas"`
    Replicas []ReplicaInfo `json:"replicas"`
}

var (
    nodes = make(map[string]*Node)
    nodesMu sync.Mutex

    services = make(map[string]*Service)
    servicesMu sync.Mutex
)

func main() {
    rand.Seed(time.Now().UnixNano())
    mux := http.NewServeMux()
    mux.HandleFunc("/nodes/register", handleNodeRegister)
    mux.HandleFunc("/nodes", handleNodes)
    mux.HandleFunc("/status", handleStatus)
    mux.HandleFunc("/services", handleServices)
    mux.HandleFunc("/services/", handleServiceScale) // /services/{name}/scale

    // background reconciler
    go reconcilerLoop()

    log.Printf("controller listening on %s", listen)
    log.Fatal(http.ListenAndServe(listen, mux))
}

func handleNodeRegister(w http.ResponseWriter, r *http.Request) {
    b, _ := io.ReadAll(r.Body)
    var info struct{ NodeID string `json:"node_id"`; Addr string `json:"addr"` }
    json.Unmarshal(b, &info)
    nodesMu.Lock()
    nodes[info.NodeID] = &Node{ID: info.NodeID, Addr: info.Addr, LastSeen: time.Now()}
    nodesMu.Unlock()
    w.Write([]byte("ok"))
    log.Printf("node registered: %s %s", info.NodeID, info.Addr)
}

func handleNodes(w http.ResponseWriter, r *http.Request) {
    nodesMu.Lock()
    defer nodesMu.Unlock()
    list := make([]*Node,0,len(nodes))
    for _, n := range nodes { list = append(list,n) }
    b, _ := json.Marshal(list)
    w.Write(b)
}

func handleStatus(w http.ResponseWriter, r *http.Request) {
    // gather nodes + services
    nodesMu.Lock()
    copyNodes := make([]*Node,0,len(nodes))
    for _, n := range nodes { copyNodes = append(copyNodes,n) }
    nodesMu.Unlock()

    servicesMu.Lock()
    copySvcs := make([]*Service,0,len(services))
    for _, s := range services { copySvcs = append(copySvcs,s) }
    servicesMu.Unlock()

    out := map[string]interface{}{"nodes":copyNodes, "services": copySvcs, "time": time.Now()}
    b, _ := json.MarshalIndent(out, "", "  ")
    w.Write(b)
}

func handleServices(w http.ResponseWriter, r *http.Request) {
    if r.Method == "POST" {
        b, _ := io.ReadAll(r.Body)
        var req struct{ Name string `json:"name"`; Desired int `json:"desired_replicas"` }
        json.Unmarshal(b, &req)
        servicesMu.Lock()
        services[req.Name] = &Service{Name: req.Name, Desired: req.Desired, Replicas: []ReplicaInfo{}}
        servicesMu.Unlock()
        w.Write([]byte("ok"))
        return
    }
    // GET list
    servicesMu.Lock()
    list := make([]*Service,0,len(services))
    for _, s := range services { list = append(list,s) }
    servicesMu.Unlock()
    b, _ := json.Marshal(list)
    w.Write(b)
}

func handleServiceScale(w http.ResponseWriter, r *http.Request) {
    // expecting /services/{name}/scale
    path := r.URL.Path
    // trim prefix
    p := path[len("/services/"):]
    if r.Method == "POST" {
        // simpler: accept /services/{name}/scale exactly
        if len(p) > 6 && p[len(p)-6:] == "/scale" {
            name := p[:len(p)-6]
            b, _ := io.ReadAll(r.Body)
            var req struct{ Replicas int `json:"replicas"` }
            json.Unmarshal(b, &req)
            servicesMu.Lock()
            s, ok := services[name]
            if !ok { servicesMu.Unlock(); w.WriteHeader(404); w.Write([]byte("service not found")); return }
            s.Desired = req.Replicas
            servicesMu.Unlock()
            w.Write([]byte("ok"))
            return
        }
    }
    w.WriteHeader(404)
}

// reconcilerLoop: every N sec, ensure desired replicas exist by talking to agents
func reconcilerLoop() {
    ticker := time.NewTicker(5 * time.Second)
    for range ticker.C {
        // refresh nodes last seen (simple liveness check)
        nodesMu.Lock()
        for _, n := range nodes {
            // ping node /agent/replicas
            url := fmt.Sprintf("http://%s/agent/replicas", n.Addr)
            resp, err := http.Get(url)
            if err != nil {
                // mark as old but keep
                log.Printf("node ping failed %s: %v", n.ID, err)
                continue
            }
            resp.Body.Close()
            n.LastSeen = time.Now()
        }
        nodesMu.Unlock()

        // for each service, ensure desired
        servicesMu.Lock()
        for _, svc := range services {
            // count current running replicas across nodes
            current := 0
            var existing []ReplicaInfo
            // fetch from nodes
            nodesMu.Lock()
            nodeList := make([]*Node,0,len(nodes))
            for _, n := range nodes { nodeList = append(nodeList,n) }
            nodesMu.Unlock()
            for _, n := range nodeList {
                url := fmt.Sprintf("http://%s/agent/replicas", n.Addr)
                resp, err := http.Get(url)
                if err != nil { continue }
                var repList []ReplicaInfo
                b, _ := io.ReadAll(resp.Body)
                resp.Body.Close()
                json.Unmarshal(b, &repList)
                for _, r := range repList {
                    if r.State == "running" { current++; existing = append(existing, r) }
                }
            }

            if current < svc.Desired {
                need := svc.Desired - current
                log.Printf("service %s: need +%d replicas (have %d want %d)", svc.Name, need, current, svc.Desired)
                // create replicas round-robin on nodes
                nodesMu.Lock()
                nodeSlice := make([]*Node,0,len(nodes))
                for _, n := range nodes { nodeSlice = append(nodeSlice,n) }
                nodesMu.Unlock()
                if len(nodeSlice)==0 { log.Println("no nodes available") }
                for i:=0;i<need;i++ {
                    if len(nodeSlice)==0 { break }
                    n := nodeSlice[i%len(nodeSlice)]
                    repID := fmt.Sprintf("%s-%d", svc.Name, rand.Intn(1000000))
                    startReq := map[string]interface{}{"action":"start","service":svc.Name,"replica_id":repID,"args":[]string{}}
                    b, _ := json.Marshal(startReq)
                    http.Post(fmt.Sprintf("http://%s/agent/exec", n.Addr), "application/json", bytes.NewReader(b))
                }
            }

            if current > svc.Desired {
                excess := current - svc.Desired
                log.Printf("service %s: need -%d replicas", svc.Name, excess)
                // stop some replicas (stop oldest)
                stopped := 0
                for _, r := range existing {
                    if stopped>=excess { break }
                    // find node where this replica lives — naive: query nodes again
                    nodesMu.Lock()
                    for _, n := range nodes {
                        url := fmt.Sprintf("http://%s/agent/replicas", n.Addr)
                        resp, err := http.Get(url)
                        if err!=nil { continue }
                        var repList []ReplicaInfo
                        b, _ := io.ReadAll(resp.Body)
                        resp.Body.Close()
                        json.Unmarshal(b, &repList)
                        for _, rr := range repList {
                            if rr.ReplicaID==r.ReplicaID {
                                // stop on this node
                                stopReq := map[string]interface{}{"action":"stop","replica_id":r.ReplicaID}
                                bb, _ := json.Marshal(stopReq)
                                http.Post(fmt.Sprintf("http://%s/agent/exec", n.Addr), "application/json", bytes.NewReader(bb))
                                stopped++
                                break
                            }
                        }
                    }
                    nodesMu.Unlock()
                }
            }
        }
        servicesMu.Unlock()
    }
}
