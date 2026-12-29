import json, sys, urllib.parse

from sims import ask, logged

SECRET = "invented-key-1"
JSON, TEXT, FORM = "application/json", "text/plain", "application/x-www-form-urlencoded"
OBJECT = json.dumps({"grant_type": "none", "client_secret": SECRET})
PART = f'--cut\r\nContent-Disposition: form-data; name="client_secret"\r\n\r\n{SECRET}\r\n--cut--\r\n'
BODIES = {
    "JSON": (OBJECT, JSON),
    "JSON, as a form": (OBJECT, FORM),
    "JSON, escaped, as a form": (urllib.parse.quote(OBJECT), FORM),
    "JSON, escaped, as text": (urllib.parse.quote(OBJECT), TEXT),
    "a list": (f'["{SECRET}"]', JSON),
    "parts": (PART, "multipart/form-data; boundary=cut"),
    "XML": (f"<client_secret>{SECRET}</client_secret>", "application/xml"),
    "lines": (f"grant_type=none\nclient_secret={SECRET}", TEXT),
    "lines, as a form": (f"grant_type=none\nclient_secret={SECRET}", FORM),
    "semicolons": (f"grant_type=none;client_secret={SECRET}", FORM),
    "a form": (f"grant_type=none&scope=open id&resource[]=a&client_secret={SECRET}\n", FORM),
    "a form, as text": (f"grant_type=none&client_secret={SECRET}", TEXT),
    "nothing": ("", FORM),
}


def oidc(at):
    for body, kind in BODIES.values():
        ask(f"http://127.0.0.1:{at}/token", body.encode(), kind)


modes = {"oidc": (oidc, 'version: 1\nclients: [{ id: web, redirect_uris: ["http://127.0.0.1/cb"], scopes: [openid] }]\nusers: [{ id: bob }]\n')}
for _, entries, printed in logged(sys.argv[1], "", modes):
    for name, entry in zip(BODIES, entries):
        print(f"{name}: {json.dumps(entry['form'] or entry.get('body_text'), sort_keys=True)}, {entry['error']}")
    print(f"the log and the printed messages hold the secret {(json.dumps(entries) + printed).count(SECRET)} times")
