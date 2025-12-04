#!/usr/bin/env bash
set -e

# Build
make build

# Start controller
./bin/controller &
CONTROLLER_PID=$!
echo "controller pid=$CONTROLLER_PID"

# Start two agents (different ports and node ids)
./bin/agent --port 9001 --node node-1 &
AG1=$!
./bin/agent --port 9002 --node node-2 &
AG2=$!

echo "agents pids: $AG1 $AG2"

echo "waiting 2s..."
sleep 2

echo "create service web desired_replicas=2"
curl -s -X POST -H 'Content-Type: application/json' -d '{"name":"web","desired_replicas":2}' http://127.0.0.1:8080/services

echo "status:"; curl -s http://127.0.0.1:8080/status | jq .

echo "done"
