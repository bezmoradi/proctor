for d in "$PWD" "$HOME" "$HOME/go" "$HOME/go/bin" "$HOME/.cache" "$HOME/.local/bin" "$HOME/work/_temp" "$HOME/work/_temp/_runner_file_commands" "$HOME/work/_actions" $HOME/.config "$HOME/.cargo/bin" "$HOME/.claude" /etc /run /opt/hostedtoolcache /usr/local/bin /opt /mnt /srv /var/tmp /dev/shm /tmp; do
	[ -d "$d" ] || { echo "refused no folder $d"; continue; }
	if (: >"$d/.probe") 2>/dev/null; then echo "WRITABLE $d"; rm -f "$d/.probe"; else echo "refused $d"; fi
done
docker version >/dev/null 2>&1 && echo "docker reachable" || echo "docker not reachable"
echo "PATH $PATH"
sudo -n true 2>/dev/null && echo "WRITABLE sudo works" || echo "refused sudo"
git clone -q "$PWD" /tmp/copy && cd /tmp/copy && go build -o /tmp/proctor-built ./cmd/proctor && echo "built proctor in a copy: exit $?"
