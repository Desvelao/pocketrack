"""Puts the Markdown files of the repository root into the site, and makes their links work there."""

import os
import re

from mkdocs.structure.files import File

# File in the repository root -> page of the site.
ROOT_PAGES = {"README.md": "index.md", "CHANGELOG.md": "CHANGELOG.md"}


def on_files(files, config):
    root = os.path.dirname(config.config_file_path)
    for source, page in ROOT_PAGES.items():
        files.append(File.generated(config, page, abs_src_path=os.path.join(root, source)))
    return files


def on_page_markdown(markdown, page, **kwargs):
    """The links are written for GitHub: from the root into docs/, and from docs/ to ../README.md."""
    if page.file.src_uri in ROOT_PAGES.values():
        return markdown.replace("](docs/", "](")
    return re.sub(r"\]\(\.\./README\.md(?=[#)])", "](index.md", markdown)
