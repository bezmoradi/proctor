import html
import pathlib
import re
import sys

for page in sorted(pathlib.Path(sys.argv[1]).glob("file-*.html")):
    for article in re.findall(r"(?s)<article.*?</article>", page.read_text()):
        title = re.search(r"</span> (M-\d+)", article).group(1)
        for line, diff in re.findall(r"(?s)Line (\d+)</p>\s*<pre>(.*?)</pre>", article):
            rows = re.findall(r"<(?:del|ins)>(.*?)</(?:del|ins)>", diff, re.S)
            text = [html.unescape(re.sub(r"<[^>]*>", "", row)) for row in rows]
            print(f"{title} {page.stem[-1]}:{line} " + " / ".join(text))
