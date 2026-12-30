#!/bin/sh
tmp=$(mktemp -d) || exit 9
script=$PWD/proctor/environments/selfcheck/reported-runs/pinned.py
. proctor/environments/selfcheck/review/lib.sh
repo pinned
mkdir -p proctor/drivers/app "$tmp/docker"
echo 'print()' >proctor/drivers/app/driver.py
cat >proctor/proctor.yaml <<'Y'
project: pinned
manifest: manifest.yaml
drivers:
  app: { command: [python3, driver.py], image: "registry.example.invalid/app:1", operations: { read: observe }, policy: {} }
Y
hangs() {
	cat >"$tmp/docker/docker" <<S
#!/bin/sh
case \$1 in
$1) ;;
buildx) echo '{}' && exit ;;
*) exit 1 ;;
esac
echo \$\$ >"$tmp/pid"
exec sleep 300
S
	chmod +x "$tmp/docker/docker"
}
interrupted() {
	PATH=$tmp/docker:$PATH python3 -I "$script" "$tmp/pid" "$1" "$2"
}
hangs buildx
interrupted SIGTERM "reads the tag"
interrupted SIGINT "reads the tag"
hangs image
interrupted SIGTERM "looks for the image"
hangs pull
interrupted SIGTERM "pulls the image"
