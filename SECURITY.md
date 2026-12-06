# Security Policy / 安全策略

## 支持的版本

安全修复应用于 `main` 分支的最新版本：

| 版本 / 分支 | 支持状态 |
| :--- | :--- |
| `main`（最新） | :white_check_mark: 支持安全更新 |
| 历史旧提交 | :x: 不再维护 |

---

## 漏洞反馈

**请勿通过公开的 GitHub Issue 提交安全漏洞。**

如果你发现了安全隐患（例如：`bmc-manager` Web 表单输入注入、YAML/JSON 配置注入或路径穿越、`alert-webhook` 签名/转发缺陷、容器权限过大或依赖镜像漏洞等），请通过以下私密渠道联系维护者：

1. **Email**：发送报告至 **maxssr6@163.com**，邮件标题请注明 `[Security] bmc-monitor: <简短描述>`。
2. **GitHub**：联系 [@ion-lgb](https://github.com/ion-lgb)（或通过仓库安全公告通道反馈）。

请在报告中附带：
- 漏洞详情与潜在影响范围
- 复现步骤或最小复现配置（请务必移除真实 BMC IP、账号密码及 Webhook 密钥）

### 响应时间

- **确认收到**：3 个工作日内
- **评估与定位**：7 天内
- **修复与披露**：验证修复后推送至 `main` 并说明影响与升级建议。

---

## 部署安全提示

- **仅限内网部署**：`bmc-manager`（`8080`）与 `Prometheus`（`9090`）默认不内置身份认证，**切勿直接暴露到公网**；如确需远程访问，请参考仓库文档通过 FRP / Nginx 反向代理并配置 HTTPS 与强访问控制。
- **凭据最小权限**：建议在服务器 BMC 中为监控创建**仅只读（Read-Only / User）**权限的专用 IPMI 账号，不要使用 Administrator 账号。
- **妥善保管运行时配置**：`ipmi_exporter/ipmi.yml` 中保存明文 BMC 凭据，`.env` 与 `.snmp-creds` 包含密钥，切勿提交到 Git 仓库或粘贴至公开 Issue。
