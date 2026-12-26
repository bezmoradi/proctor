import os
import socket
import ssl

from simulators import FOLDER, start, write

AUTHORITY = os.path.join(FOLDER, "ca.pem")
USERS = """version: 1
users:
  - name: a@example.test
    password_env: MPW
    addresses: [a@example.test]
    messages: [{ folder: INBOX, from: c@example.test, to: [a@example.test], subject: hi, text: hello }]
"""


def start_mail():
    return start("mail", "--smtp", "127.0.0.1:0", "--imaps", "127.0.0.1:0", "--control", "127.0.0.1:0", "--tls-name", "127.0.0.1", "--ca-out", AUTHORITY, "--file", write("mail.yaml", USERS))


class Mailbox:
    def __init__(self, port):
        context = ssl.create_default_context(cafile=AUTHORITY)
        self.connection = context.wrap_socket(socket.create_connection(("127.0.0.1", port), timeout=10), server_hostname="127.0.0.1")
        self.answers = self.connection.makefile("rb")
        self.answers.readline()

    def send(self, line):
        return self.exchange(f"t {line}\r\n".encode(), "t")

    def exchange(self, sent, last_tag):
        said = []
        try:
            self.connection.sendall(sent)
            while not said or not said[-1].startswith(last_tag + " "):
                got = self.answers.readline().decode()
                if not got:
                    said.append("closed")
                    break
                said.append(got.strip())
        except OSError as error:
            said.append(type(error).__name__)
        return " | ".join(said)

    def login(self):
        self.send("LOGIN a@example.test mail-password-1")
        self.send("EXAMINE INBOX")
        return self
