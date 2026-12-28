#!/usr/bin/env bash
# End-to-end check of an image against the real Docker daemon (CI): back up a busybox app (pre_cmd runs
# inside it), break its data, restore it, then restore again recreating the container.
#   tests/docker-e2e.sh <image>
set -euo pipefail
IMAGE="$1"
BASE=http://127.0.0.1:18095
H=(-H "X-CBM-CSRF: 1" -H "Content-Type: application/json")

MEDIA=/DATA/AppData/e2e-app/media # another disk, mounted inside the data of the app
cleanup() { docker rm -f bm-e2e e2e-app e2e-other e2e-guest >/dev/null 2>&1 || true; sudo umount "$MEDIA" 2>/dev/null || true; mountpoint -q "$MEDIA" && exit 1; sudo rm -rf /DATA/AppData/e2e-app /DATA/Backups; }
trap 'docker logs bm-e2e 2>&1 | tail -50; cleanup' EXIT
cleanup

sudo mkdir -p /DATA/AppData/e2e-app/db /DATA/Backups
echo "hello" | sudo tee /DATA/AppData/e2e-app/data.txt >/dev/null
echo "rows" | sudo tee /DATA/AppData/e2e-app/db/table >/dev/null
sudo chown -R 999:998 /DATA/AppData/e2e-app/db && sudo chmod 700 /DATA/AppData/e2e-app/db

sudo mkdir -p "$MEDIA" /DATA/AppData/e2e-app/shared
# another container of the same compose project with its own folder in there: it is backed up with that one
docker run -d --name e2e-other --label com.docker.compose.project=e2e-app -v /DATA/AppData/e2e-app/shared:/data busybox:stable sh -c 'echo theirs > /data/f; exec sleep 1d' >/dev/null
# and one that only uses a folder of the app: nobody else would back it up, so it stays in this backup
docker run -d --name e2e-guest -v /DATA/AppData/e2e-app/used:/data busybox:stable sh -c 'echo ours > /data/g; exec sleep 1d' >/dev/null

docker network create --subnet 10.231.7.0/24 e2e-front >/dev/null
docker network create e2e-back >/dev/null
docker create --name e2e-app -v /DATA/AppData/e2e-app:/config -v /anon --network e2e-front --ip 10.231.7.9 --network-alias web \
  --cpus 0.5 --memory 128m --pids-limit 200 --ulimit nofile=2048:4096 --log-driver json-file --log-opt max-size=1m --group-add 44 \
  --pid host --health-cmd true --health-interval 5s --stop-signal SIGINT --init --dns 9.9.9.9 -t busybox:stable sleep 1d >/dev/null
docker network connect --alias db-client e2e-back e2e-app
docker start e2e-app >/dev/null
# what a recreated container must have in common with the first one
shape() {
  docker inspect e2e-app | python3 -c '
import json, sys
c = json.load(sys.stdin)[0]
h = {k: v for k, v in c["HostConfig"].items() if k != "Binds"}  # the anonymous volume is named there now
n = {k: [sorted(set(v["Aliases"] or []) - {c["Id"][:12]}), v["IPAMConfig"] or {}] for k, v in c["NetworkSettings"]["Networks"].items()}
cfg = {k: v for k, v in c["Config"].items() if not k.startswith("Attach")}
print(json.dumps([cfg, h, n], indent=1, sort_keys=True))'
}
docker run -d --name bm-e2e -p 18095:8095 -e AUTH_DISABLED=1 -e BACKUP_ROOT=/DATA/Backups \
  -v /var/run/docker.sock:/var/run/docker.sock -v /DATA:/DATA:rslave -v /var/lib/docker/volumes:/var/lib/docker/volumes "$IMAGE" >/dev/null
for i in $(seq 1 40); do curl -fsS "$BASE/api/health" >/dev/null 2>&1 && break; sleep 1; done
# mounted while Backup Manager runs: it only sees it because of rslave, which the compose file must have too
sudo mount -t tmpfs tmpfs "$MEDIA"
echo film | sudo tee "$MEDIA/film" >/dev/null
docker compose -f "$(dirname "$0")/../docker-compose.yml" config | grep -q 'propagation: rslave'

wait_task() {
  for i in $(seq 1 120); do
    st=$(curl -fsS "$BASE/api/task-status")
    if echo "$st" | grep -q '"active":false'; then echo "$st"; return; fi
    sleep 1
  done
  echo "task did not finish" >&2; exit 1
}
need() { echo "$1" | grep -q "$2" || { echo "expected $2 in: $1" >&2; exit 1; }; }

curl -fsS "${H[@]}" -X POST "$BASE/api/settings" -d '{"min_free_ssd_gb": 0, "backup_mode": "local"}' >/dev/null
curl -fsS "${H[@]}" -X POST "$BASE/api/apps/e2e-app/settings" -d '{"pre_cmd": "echo dumped > /config/dump.sql", "stop_during_backup": true}' >/dev/null
need "$(curl -fsS "$BASE/api/overview")" '"name":"e2e-app"'
docker exec e2e-app sh -c 'echo anon > /anon/f'

curl -fsS "${H[@]}" -X POST "$BASE/api/backup/e2e-app" >/dev/null
need "$(wait_task)" '"status":"completed"'
[ "$(docker inspect -f '{{.State.Running}}' e2e-app)" = true ]
VER=$(curl -fsS "$BASE/api/overview" | python3 -c 'import json,sys; print([b["version_id"] for b in json.load(sys.stdin)["backups"] if b["app_name"]=="e2e-app"][0])')

LIST=$(sudo tar -tzf "/DATA/Backups/apps/e2e-app/$VER/appdata.tar.gz")
! echo "$LIST" | grep -E 'media/film|shared/f' || { echo "packed what is not the app's" >&2; exit 1; }
echo "$LIST" | grep -q 'used/g' || { echo "used/g is in no backup" >&2; exit 1; }
docker exec e2e-other sh -c 'echo newer > /data/f'

check() {
  [ "$(sudo cat /DATA/AppData/e2e-app/data.txt)" = hello ]
  [ "$(sudo cat /DATA/AppData/e2e-app/dump.sql)" = dumped ]
  [ "$(sudo stat -c '%a %u:%g' /DATA/AppData/e2e-app/db)" = "700 999:998" ]
  [ ! -e /DATA/AppData/e2e-app/junk ]
  mountpoint -q "$MEDIA" && [ "$(sudo cat "$MEDIA/film")" = film ]
  [ "$(docker exec e2e-other cat /data/f)" = newer ]
}
break_data() { sudo rm -rf /DATA/AppData/e2e-app/db; echo junk | sudo tee /DATA/AppData/e2e-app/junk >/dev/null; }

break_data
curl -fsS "${H[@]}" -X POST "$BASE/api/restore" -d "{\"app_name\": \"e2e-app\", \"version_id\": \"$VER\"}" >/dev/null
need "$(wait_task)" '"status":"completed"'
check
[ "$(docker inspect -f '{{.State.Running}}' e2e-app)" = true ]

shape > /tmp/e2e-shape
OLD_ID=$(docker inspect -f '{{.Id}}' e2e-app)
break_data
curl -fsS "${H[@]}" -X POST "$BASE/api/restore" -d "{\"app_name\": \"e2e-app\", \"version_id\": \"$VER\", \"recreate_container\": true}" >/dev/null
need "$(wait_task)" '"status":"completed"'
check
[ "$(docker inspect -f '{{.State.Running}}' e2e-app)" = true ]
[ "$(docker inspect -f '{{.Id}}' e2e-app)" != "$OLD_ID" ]
shape | diff /tmp/e2e-shape -
# the anonymous volume is attached again, not replaced by an empty one
[ "$(docker exec e2e-app cat /anon/f)" = anon ]

# as on a new machine: container and volume are gone, both come back
docker rm -f -v e2e-app >/dev/null
VOL=$(sudo python3 -c 'import json,sys; print([m["Name"] for m in json.load(open(sys.argv[1]))["Mounts"] if m["Type"]=="volume"][0])' "/DATA/Backups/apps/e2e-app/$VER/container_spec.json")
docker network rm e2e-front e2e-back >/dev/null
docker volume rm "$VOL" >/dev/null 2>&1 || true
curl -fsS "${H[@]}" -X POST "$BASE/api/restore" -d "{\"app_name\": \"e2e-app\", \"version_id\": \"$VER\", \"recreate_container\": true}" >/dev/null
need "$(wait_task)" '"status":"completed"'
check
[ "$(docker exec e2e-app cat /anon/f)" = anon ]
docker volume inspect "$VOL" >/dev/null
# the networks came back without the subnet, so without the fixed address; all else is the same
diff <(tr -d ' \n' < /tmp/e2e-shape | sed 's/"IPv4Address":"10.231.7.9"//') <(shape | tr -d ' \n')

# an app that crash-loops on bad data: a restore stops the loop, and warns when it starts again
sudo mkdir -p /DATA/AppData/e2e-loop && sudo touch /DATA/AppData/e2e-loop/ok
docker run -d --name e2e-loop --restart always -v /DATA/AppData/e2e-loop:/config busybox:stable sh -c 'test -e /config/ok && exec sleep 1d; exit 3' >/dev/null
newest() { curl -fsS "$BASE/api/overview" | python3 -c 'import json,sys; print([b["version_id"] for b in json.load(sys.stdin)["backups"] if b["app_name"]=="e2e-loop"][0])'; }
backup_loop() { curl -fsS "${H[@]}" -X POST "$BASE/api/backup/e2e-loop" >/dev/null; need "$(wait_task)" '"status":"completed"'; newest; }
GOOD=$(backup_loop)
sudo rm /DATA/AppData/e2e-loop/ok
BAD=$(backup_loop)
[ "$GOOD" != "$BAD" ]
docker restart -t 0 e2e-loop >/dev/null
restore_loop() {
  curl -fsS "${H[@]}" -X POST "$BASE/api/restore" -d "{\"app_name\": \"e2e-loop\", \"version_id\": \"$1\", \"recreate_container\": $2}" >/dev/null
  wait_task
}
for recreate in false true; do
  st=$(restore_loop "$GOOD" $recreate)
  need "$st" '"status":"completed"'
  ! echo "$st" | grep -q 'Cảnh báo' || { echo "unexpected warning: $st" >&2; exit 1; }
  [ "$(docker inspect -f '{{.State.Status}}' e2e-loop)" = running ]
  st=$(restore_loop "$BAD" $recreate)
  need "$st" '"status":"completed"'
  need "$st" 'khởi động lại liên tục'
done
docker rm -f e2e-loop >/dev/null

curl -fsS "${H[@]}" -X POST "$BASE/api/verify/run" >/dev/null
need "$(wait_task)" '"status":"completed"'
echo "e2e OK: $IMAGE"
