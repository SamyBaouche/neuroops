"""MkDocs hook: links that leave docs/ go to the file on GitHub."""

import os
import re

REPO = "https://github.com/SamyBaouche/neuroops/blob/main/"
LINK = re.compile(r"\]\((?!https?:|#|mailto:)([^)\s#]+)(#[^)\s]*)?\)")


def on_page_markdown(markdown, page, config, files):
    folder = os.path.dirname(page.file.src_uri)

    def fix(match):
        target, anchor = match[1], match[2] or ""
        path = os.path.normpath(os.path.join("docs", folder, target))
        if not path.startswith("docs" + os.sep):
            return f"]({REPO}{path}{anchor})"
        if os.path.isdir(path):  # a link to a folder: its index page
            return f"]({os.path.join(target, 'README.md')}{anchor})"
        return match[0]

    return LINK.sub(fix, markdown)
