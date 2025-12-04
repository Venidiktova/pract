# cluster-demo

Демо-кластер без контейнеризации: controller + agents + payload.

## Быстрая сборка

```bash
make build
```

## Локальное демо (на одной машине)

Скрипт `scripts/deploy_local.sh` запустит контроллер и два агента в отдельных фоновых процессах (для простой демонстрации).

```bash
chmod +x scripts/deploy_local.sh
./scripts/deploy_local.sh
```

API контроллера:
- GET  http://127.0.0.1:8080/status
- GET  http://127.0.0.1:8080/nodes
- POST http://127.0.0.1:8080/services  (JSON: name, desired_replicas)
- POST http://127.0.0.1:8080/services/{name}/scale (JSON: replicas)

API агента (по умолчанию каждый слушает на 9001/9002):
- POST /agent/register (автоматически отправляется при старте агента)
- POST /agent/exec (controller вызывает для старта/стопа реплик)
- GET  /agent/replicas

Примеры:

Создать сервис и развернуть 2 реплики:
```bash
curl -s -X POST -H 'Content-Type: application/json' -d '{"name":"web","desired_replicas":2}' http://127.0.0.1:8080/services
```

Увеличить:
```bash
curl -s -X POST -H 'Content-Type: application/json' -d '{"replicas":4}' http://127.0.0.1:8080/services/web/scale
```

Проверить статус:
```bash
curl -s http://127.0.0.1:8080/status | jq .
```
