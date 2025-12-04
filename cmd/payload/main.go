package main

import (
    "flag"
    "fmt"
    "log"
    "math/rand"
    "net/http"
    "os"
    "os/signal"
    "strconv"
    "syscall"
    "time"
)

var (
    port = flag.Int("port", 0, "port to listen (0 - random)")
    workload = flag.String("workload", "demo", "workload name")
)

func main() {
    flag.Parse()
    if *port == 0 {
        rand.Seed(time.Now().UnixNano())
        *port = 8000 + rand.Intn(1000)
    }

    mux := http.NewServeMux()
    mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
        w.WriteHeader(200)
        w.Write([]byte("ok"))
    })
    mux.HandleFunc("/work", func(w http.ResponseWriter, r *http.Request) {
        // Эмулируем небольшую работу
        delay := rand.Intn(200) + 50
        time.Sleep(time.Duration(delay) * time.Millisecond)
        w.Write([]byte(fmt.Sprintf("worked %d ms on %s", delay, *workload)))
    })
    mux.HandleFunc("/info", func(w http.ResponseWriter, r *http.Request) {
        w.Write([]byte(fmt.Sprintf("pid=%d port=%d workload=%s", os.Getpid(), *port, *workload)))
    })

    srv := &http.Server{Addr: ":" + strconv.Itoa(*port), Handler: mux}

    go func() {
        log.Printf("payload starting on :%d (pid=%d)", *port, os.Getpid())
        if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
            log.Fatalf("payload server failed: %v", err)
        }
    }()

    // graceful shutdown on SIGTERM
    sig := make(chan os.Signal, 1)
    signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
    <-sig
    log.Println("payload shutting down")
    srv.Close()
}
