## 变更摘要

<!-- 简要说明本 PR 解决的问题或新增的功能，如有对应 Issue 请使用 Closes #xxx 关联 -->

## 变更类型

- [ ] 新功能 / 新看板指标
- [ ] Bug 修复
- [ ] 告警规则 / Webhook 通知调整
- [ ] 文档 / 配置示例更新
- [ ] 测试 / CI 完善

## 验证清单

- [ ] `python -m pytest -q` 全部通过（含 `test_configs.py` 全仓库 YAML/JSON 校验）
- [ ] `promtool check rules prometheus/rules/ipmi.yml` 校验通过
- [ ] `docker compose -f docker-compose.yml config --quiet` 校验通过
- [ ] 确认未提交 `.env`、`ipmi_exporter/ipmi.yml`、`prometheus/targets/bmc-targets.json`、`.snmp-creds` 或任何真实 BMC 密码 / Webhook 密钥
- [ ] 如涉及 `bmc-manager` 配置写入，仍保持临时文件 + `os.replace` 原子写入与双文件一致性
- [ ] 如涉及 Web 界面或 Grafana 看板改动，已附带脱敏后的截图
- [ ] 确认本次贡献遵循 **MIT License**
