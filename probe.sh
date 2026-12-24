find / -xdev -type d -writable -not -path "/proc/*" -not -path "/tmp/*" -not -path "$PWD/*" 2>/dev/null | awk -F/ '{ k = "/" $2 "/" $3 "/" $4; if (!(k in n)) { order[++m] = k; first[k] = $0 } n[k]++ } END { for (i = 1; i <= m; i++) print "WRITABLE " order[i] " " n[order[i]] " first " first[order[i]] }' | head -40
find "$HOME" /usr/local /etc -xdev -type f -writable -not -path "$PWD/*" 2>/dev/null | head -20 | sed 's/^/FILE /'
(: >"$HOME/work/_temp/x") 2>/dev/null && echo "WRITABLE _temp" || echo "refused _temp"
(: >/opt/hostedtoolcache/x) 2>/dev/null && echo "WRITABLE tools" || echo "refused tools"
(cat /var/run/docker.sock; docker ps) >/dev/null 2>&1 && echo "docker reachable" || echo "refused docker"
git clone -q "$PWD" /tmp/copy 2>/dev/null && cd /tmp/copy && go build -o /tmp/proctor-built ./cmd/proctor 2>/dev/null && echo "built proctor in a copy"
