# docker-mcp

一个 stdio 协议的 MCP 服务器，连接已存在的 Docker 容器，让 agent 在其中执行命令并在无需重复审批的情况下把本地文件复制进去。

## 工具

| 工具 | 审批 | 说明 |
|---|---|---|
| `exec` | 可自动批准 | 在容器内以 `/tmp` 为工作目录用 bash 执行命令，返回 `exit_code`、`timed_out` 与合并后的 stdout/stderr 输出。超时（默认 120 秒）或被取消时，向命令所在进程组发送 TERM，3 秒后发送 KILL。 |
| `request_access` | 需人工批准 | 批准把本地文件或目录复制进容器，批准后立即执行第一次复制。批准目录即覆盖其中的所有文件。 |
| `copy` | 可自动批准 | 重新复制已批准的文件或目录；当前会话未批准该路径时失败。 |

复制到容器的文件按内容哈希存放：`/tmp/copied/<完整 SHA-256 前两位>/<完整 SHA-256>`，相同内容自动去重，目标已存在时不再传输。文件内容通过 exec 流直接写入（`cat > path`）而不打包解包；复制目录时逐个文件复制，响应给出每个相对路径对应的容器内绝对路径。审批仅保存在服务器进程内存中，进程退出即失效。

## 依赖

- Go 1.27+（构建用）
- 可通过 `DOCKER_HOST` 或默认 socket 访问的 Docker daemon

## 构建与安装

```sh
CGO_ENABLED=0 go build -trimpath -o ~/.local/bin/docker-mcp .
```

## 配置

| 环境变量 | 必填 | 说明 |
|---|---|---|
| `DOCKER_MCP_CONTAINER` | 是 | 要连接的容器名或 ID |

## MCP 客户端配置

```json
{
  "mcpServers": {
    "docker": {
      "command": "docker-mcp",
      "env": { "DOCKER_MCP_CONTAINER": "agent-sandbox" }
    }
  }
}
```

建议在客户端中自动批准 `exec` 与 `copy` 两个工具，`request_access` 保持手动批准。

## 容器准备

服务器只使用已存在的容器，不会创建或启动容器。文件落在 `/tmp` 下，若希望这些文件不随容器持久化，请把 `/tmp` 挂载为 tmpfs。示例：

```sh
docker run -d --name agent-sandbox --restart unless-stopped --user root \
  --add-host host.docker.internal:host-gateway \
  --tmpfs "/tmp:rw,nosuid,nodev,exec,relatime,mode=1777,size=2048m" \
  debian:testing sleep infinity
```
