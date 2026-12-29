import http.server, json, signal, subprocess, sys, threading

binding, *command = sys.argv[1:]
stats = {"receiver": "proctor-sim otel", "next_log_seq": 1, "refused": {"logs": 0, "logs_requests": 0}}
asked, over = threading.Event(), threading.Event()


class Receiver(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        answer = json.dumps(stats).encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(answer)))
        self.end_headers()
        self.wfile.write(answer)

    def do_POST(self):
        asked.set()
        over.wait()

    def log_message(self, *args):
        pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Receiver)
server.daemon_threads = True
threading.Thread(target=server.serve_forever, daemon=True).start()
with open(binding, "w") as f:
    f.write('environment: received\napp_logs: { otel: "http://127.0.0.1:%d" }\n' % server.server_port)
run = subprocess.Popen(command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
waited = asked.wait(30)
run.send_signal(signal.SIGINT)
try:
    run.wait(8)
    ended = "ended"
except subprocess.TimeoutExpired:
    ended = "went on"
over.set()
print(f"{'the receiver was asked' if waited else 'the receiver was never asked'}, then SIGINT: the run {ended}")
sys.stdout.write(run.communicate()[0])
sys.exit(run.returncode)
