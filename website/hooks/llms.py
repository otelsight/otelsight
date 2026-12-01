"""Writes llms.txt: the site's pages with their descriptions, for AI search and assistants."""

import os

_pages = []


def on_page_markdown(markdown, page, config, files):
    if page.meta.get("description"):
        _pages.append((page.title, page.canonical_url, page.meta["description"], page.is_homepage))
    return markdown


def on_post_build(config):
    lines = [f"# {config['site_name']}", "", f"> {config['site_description']}", "", "## Docs", ""]
    for title, url, description, home in _pages:
        if not home:
            lines.append(f"- [{title}]({url}): {description}")
    lines += ["", "## Source", "", f"- [Repository]({config['repo_url']}): Apache 2.0 licensed Go CLI, GitHub Action and GitLab CI include.", ""]
    with open(os.path.join(config["site_dir"], "llms.txt"), "w", encoding="utf-8") as f:
        f.write("\n".join(lines))
    _pages.clear()
