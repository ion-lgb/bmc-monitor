# 贡献指南 (Contributing Guide)

感谢关注并参与 **bmc-monitor** 的开发与完善！

## 开发环境准备

1. **Docker** 与 **Docker Compose**
2. 如需在宿主机直接调试 `bmc-manager` 或 `alert-webhook`，需 **Python 3.12+**

初始化本地运行配置（这些文件已被 `.gitignore` 忽略，切勿提交到仓库）：

```bash
git clone https://github.com/ion-lgb/bmc-monitor.git
cd bmc-monitor

cp .env.example .env
cp ipmi_exporter/ipmi.yml.example ipmi_exporter/ipmi.yml
cp prometheus/targets/bmc-targets.json.example prometheus/targets/bmc-targets.json

docker compose up -d --build
```

## 开发与代码约定

1. Fork 本仓库并从 `main` 创建独立分支进行开发。
2. **Python 规范**：遵循 PEP 8（4 空格缩进），保留类型注解、dataclass 与文档字符串，注释和用户可见文案保持中文风格。
3. **配置文件规范**：YAML / JSON 统一使用 2 空格缩进；修改 Grafana 看板 JSON 时，保持看板 `uid` 全局唯一并与 `docker-compose.yml` 采集周期一致。
4. **原子写入与挂载目录**：修改 `bmc-manager` 配置持久化逻辑时，必须保持「临时文件 + `os.replace`」的原子写入方式，且配置文件通过目录 bind-mount 挂载，确保零重启热加载与双文件一致性。
5. **严禁提交敏感信息**：`.env`、`ipmi_exporter/ipmi.yml`、`prometheus/targets/bmc-targets.json`、`.snmp-creds` 及真实 BMC 密码、钉钉/企业微信 Webhook 密钥绝不可提交。

## 提交 PR 前的检查清单

请在提交 Pull Request 前确保与 CI 一致的全部检查通过：

```bash
# 1. 运行全量 pytest（含配置解析、bmc-manager 与 alert-webhook 单元测试）
docker run --rm -v "$PWD":/repo -w /repo python:3.12-slim sh -c \
  'pip install --quiet -r bmc-manager/requirements.txt -r alert-webhook/requirements.txt pytest && python -m pytest -q'

# 2. 校验 Prometheus 告警规则
docker run --rm --entrypoint /bin/promtool -v "$PWD":/repo -w /repo \
  prom/prometheus:v3.13.1 check rules /repo/prometheus/rules/ipmi.yml

# 3. 校验 docker-compose.yml 语法
docker compose -f docker-compose.yml config --quiet
```

如涉及管理页 UI 或 Grafana 看板调整，请在 PR 说明中附带脱敏后的效果截图。

## 许可证与行为准则

- 本项目基于 [MIT License](LICENSE) 发布。
- 所有参与者请遵守本项目的 [行为准则 (CODE_OF_CONDUCT.md)](CODE_OF_CONDUCT.md)。
