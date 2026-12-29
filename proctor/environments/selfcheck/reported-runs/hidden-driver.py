import pathlib
import sys

reader, texts, driver = sys.argv[1:]
source = pathlib.Path(reader).read_text()
for old, new in {
    '    said = params["args"]["what"]\n': f'''    how, form = params["args"]["what"].split()
    said = open("{texts}/" + form, newline="").read()
    cut = said[:-20] + "..."
    if how == "dies":
        sys.stderr.write(said)
        sys.stderr.flush()
        os._exit(1)
    if how == "fails":
        return {{"error": {{"code": 1, "message": cut, "data": {{"cause": "query_error", "lasting": False}}}}}}
    if how == "words":
        said = " ".join(said.split())
''',
    '"duration_ms": 0}': '"request_excerpt": cut, "response_excerpt": cut, "duration_ms": 0}',
    '"result": result}': '**(result if "error" in result else {"result": result})}',
}.items():
    if source.count(old) != 1:
        sys.exit(f"{reader}: {old!r} stands {source.count(old)} times")
    source = source.replace(old, new)
pathlib.Path(driver).write_text(source)
