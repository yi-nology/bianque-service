"""知识库 MCP 工具注册。工具名前缀 = server 名（knowledge-base_*）。"""

import common
from mcp.server.fastmcp import FastMCP


def register(mcp: FastMCP):
    @mcp.tool()
    async def retrieve(query: str, top_k: int = 8) -> dict:
        """检索知识库文档分块（RAGFlow /api/v1/retrieval，chunk 级证据）。返回 {query, matches[]}；
        matches[].content 为命中文档分块，供蒸馏引用；检索数据集固化在代码（运维案例数据集）。"""
        return common.retrieve(query, top_k)

    @mcp.tool()
    async def health() -> dict:
        """查询知识库服务状态（base_url/dataset_ids/API key 是否已配置）。"""
        return common.health()
