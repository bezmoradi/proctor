import os
import re

from mailsim import Mailbox, start_mail
from simulators import FOLDER, ask, stop

PASSWORD = "mail-password-1"
MIB = 2**20
MAIL = b"Subject: s\r\nx LOGOUT\r\n"
THEN = b"u NOOP\r\n"


def literal(content):
    return b"{%d+}\r\n%s" % (len(content), content)


def refused():
    port = start_mail()

    def told(what, sent):
        said = Mailbox(port("imaps")).login().exchange(sent, "u")
        print(f"{what}: {re.sub('APPENDUID [0-9]+', 'APPENDUID N', said)}")

    over = MAIL * 4000
    told("a literal over the limit, then others", b"t NOOP " + literal(over) + b" " + literal(MAIL) + b" " + literal(over) + b" end\r\n" + THEN)
    told("the same, then one that waits", b"t NOOP " + literal(over) + b" " + literal(MAIL) + b" {5}\r\n" + THEN)
    told("the same, then an impossible one", b"t NOOP " + literal(over) + b" {99999999999+}\r\n" + MAIL)
    told("a long line", b"t NOOP " + b"a" * 70000 + b"\r\n" + THEN)
    told("a long line, then a literal", b"t NOOP " + b"a" * 70000 + b" " + literal(MAIL) + b"\r\n" + THEN)
    told("1001 literals", b"t NOOP" + b" {0+}\r\n" * 1001 + b" " + literal(MAIL) + b"\r\n" + THEN)
    told("the largest message", b"t APPEND " + literal(b"INBOX") + b" " + literal(b"a" * (35 * MIB)) + b"\r\n" + THEN)
    told("a message a byte larger", b"t APPEND INBOX " + literal(b"a" * (35 * MIB + 1)) + b"\r\n" + THEN)
    told("two messages of 20 MiB", b"t APPEND INBOX " + literal(b"a" * (20 * MIB)) + b" " + literal(MAIL * (20 * MIB // len(MAIL))) + b"\r\n" + THEN)
    told("mail after an impossible literal", b"t APPEND INBOX {99999999999+}\r\n" + MAIL * 30000)


def logged():
    port = start_mail()

    def told(sent, last_tag="u"):
        Mailbox(port("imaps")).exchange(sent + THEN, last_tag)

    secret = PASSWORD.encode()
    told(b"t LOGIN a@example.test {99999999999}\r\n" + secret + b"\r\n")
    told(b"t LOGIN a@example.test {99999999999}\r\n" + secret + b" again\r\n")
    told(b"t LOGIN a@example.test {99999999999}\r\nagain " + secret + b"\r\n")
    told(b"t LOGIN a@example.test {99999999999+}\r\n" + secret + b"\r\n")
    told(b"t LOGIN a@example.test " + literal(secret * 5000) + b"\r\n")
    told(b't LOGIN a@example.test "' + secret + b"\r\n")
    told(b"t UID LOGIN a@example.test " + secret + b"\r\n")
    told(b"t UID " + secret + b"\r\n")
    told(b"t AUTHENTICATE PLAIN {99999999999}\r\n" + secret + b"\r\n")
    told(b"t UID FETCH 1 (" + secret + b"\r\n")
    Mailbox(port("imaps")).login().exchange(b"t IDLE\r\n" + secret + b"\r\n", "t")
    told(b"t AUTHENTICATE " + secret + b"\r\n")
    Mailbox(port("imaps")).login().exchange(b"t APPEND INBOX " + literal(secret) + b" " + literal(b"more") + b"\r\n", "t")
    with open(os.path.join(FOLDER, "mail.log")) as log:
        text = log.read()
    for line in re.findall(r"imap #\d+ (session .*(?:BAD|BYE) .*)", text):
        print("log:", line)
    received = ask(port("http"), "GET", "/__proctor/received")
    print("received:", received[:4] + ",".join(re.findall(r'"command":"([^"]*)"', received)))
    print("their arguments:", ", ".join(re.findall(r'"args":"([^"]*)"[^}]*"command":"(?:AUTHENTICATE|APPEND)"', received)))
    print("a password in the log:", PASSWORD in text.lower())
    print("a password in received:", PASSWORD in received.lower())


try:
    refused()
    logged()
finally:
    stop()
