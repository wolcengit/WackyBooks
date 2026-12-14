# /// script
# requires-python = ">=3.10"
# dependencies = ["mcp>=1.12,<2", "httpx>=0.27,<1"]
# ///
import os
from urllib.parse import urlsplit
from xml.etree import ElementTree

import httpx
from mcp.server.fastmcp import FastMCP

server = FastMCP("WackyBooks")
atom = {"a": "http://www.w3.org/2005/Atom"}


async def catalog(path: str, page: int, **params: str) -> dict:
    if page < 1:
        raise ValueError("页码从 1 开始")
    base = os.getenv("WACKYBOOKS_URL", "http://127.0.0.1:8080").rstrip("/")
    address = urlsplit(base)
    if address.scheme != "https" and not (
        address.scheme == "http" and address.hostname in {"localhost", "127.0.0.1", "::1"}
    ):
        raise ValueError("远程 WackyBooks 地址需要使用 HTTPS")
    key = os.getenv("WACKYBOOKS_OPDS_KEY")
    if not key:
        raise ValueError("请配置 WACKYBOOKS_OPDS_KEY")
    async with httpx.AsyncClient(timeout=15) as client:
        response = await client.get(
            f"{base}/opds/{path}", params={"page": page, **params},
            headers={"Authorization": f"Bearer {key}"},
        )
        response.raise_for_status()
    feed = ElementTree.fromstring(response.content)
    if feed.tag != "{http://www.w3.org/2005/Atom}feed":
        raise ValueError("服务器未返回 OPDS 目录，请检查 WACKYBOOKS_URL")
    books = [
        {
            "id": entry.findtext("a:id", namespaces=atom),
            "title": entry.findtext("a:title", namespaces=atom),
            "authors": [name.text for name in entry.findall("a:author/a:name", atom)],
        }
        for entry in feed.findall("a:entry", atom)
    ]
    more = feed.find("a:link[@rel='next']", atom) is not None
    return {"books": books, "next_page": page + 1 if more else None}


@server.tool()
async def list_books(page: int = 1) -> dict:
    """分页浏览当前用户有权访问的电子书。"""
    return await catalog("books", page)


@server.tool()
async def search_books(query: str, page: int = 1) -> dict:
    """按关键词检索当前用户可见的书目。"""
    if not query.strip():
        raise ValueError("请输入搜索关键词")
    return await catalog("search", page, q=query.strip())


@server.tool()
async def list_favorites(page: int = 1) -> dict:
    """分页查看当前用户收藏的电子书。"""
    return await catalog("favorites", page)


if __name__ == "__main__":
    server.run(transport="stdio")
