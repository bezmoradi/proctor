import json
import pathlib
import re

LONG = 26


def secret(form, lines, end="", between="\n"):
    return between.join(f"s{form}L{n:02}~{form}+a/b&c.d$e~{n:02}" for n in range(1, lines + 1)) + end


def first(value, lines):
    return "\n".join(value.split("\n")[:lines])


def as_pattern(text):
    return re.sub(r"[\\.+*?()|\[\]{}^$]", r"\\\g<0>", text)


def as_json(text):
    return json.dumps(text)[1:-1]


FORMS = [
    ("1 line", secret("01", 1), str),
    ("1 line, break at its end", secret("02", 1, end="\n"), str.strip),
    ("3 lines", secret("03", 3), str),
    ("26 lines", secret("04", LONG), str),
    ("break at the end", secret("05", 3, end="\n"), str.strip),
    ("\\r\\n in the text", secret("06", 3), lambda value: value.replace("\n", "\r\n")),
    ("\\r\\n in the value", secret("07", 3, between="\r\n"), lambda value: value.replace("\r\n", "\n")),
    ("as JSON", secret("08", LONG), as_json),
    ("as JSON in JSON", secret("09", 3, end="\n"), lambda value: as_json(as_json(value.strip()))),
    ("cut in the middle", secret("10", LONG), lambda value: "x" * 900 + value),
    ("its first 2 lines", secret("11", 3), lambda value: first(value, 2)),
    ("2 lines in the middle", secret("12", LONG), lambda value: "\n".join(value.split("\n")[7:9])),
    ("as a pattern", secret("13", 3), as_pattern),
]


def numbers():
    return [f"{n:02}" for n in range(1, len(FORMS) + 1)]


def write_texts(folder):
    for number, (_, value, shown) in zip(numbers(), FORMS):
        pathlib.Path(folder, number).write_bytes(("the key: " + shown(value) + " was it\n").encode())
    pathlib.Path(folder, "00").write_text("fine\n")


def secrets():
    return {f"K{number}_SECRET": value for number, (_, value, _) in zip(numbers(), FORMS)}


class Table:
    def __init__(self):
        self.rows, self.hid = {}, {}

    def add(self, place, texts, only=None):
        row = self.rows.setdefault(place, dict.fromkeys(numbers(), 0))
        self.hid[place] = self.hid.get(place, False) or any("[redacted]" in text for text in texts)
        for number in [only] if only else numbers():
            row[number] += sum(len(re.findall(rf"s{number}L", text)) for text in texts)

    def show(self):
        for number, (name, _, _) in zip(numbers(), FORMS):
            print(f"{number} {name}")
        wide = max(map(len, self.rows))
        print("lines left".ljust(wide), *numbers(), "[redacted]")
        for place, row in self.rows.items():
            print(place.ljust(wide), *(str(left).rjust(2) for left in row.values()), "shown" if self.hid[place] else "none")
