import os
import yaml  # type: ignore[import-untyped]

LONG = "a value long enough to break the line limit of the formatter"  # noqa: E501
# mypy: ignore-errors

CONFIG = yaml.safe_load("a: 1")


def run():
    try:
        return os.getcwd()  # pyright: ignore[reportReturnType]
    except Exception:  # pylint: disable=broad-except
        return None  # NOQA


def check(value):
    assert value  # nosec B101
    # nosemgrep: python.lang.security.audit.eval
    return eval(value)


typeignore = "the type is ignored here"
noqanda = 1
