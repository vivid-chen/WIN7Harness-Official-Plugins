# 插件提交目录

这里接收社区提交到官方插件市场的插件包。维护者通过插件市场控制台（WIN7Harness-PluginConsole）审核、签名并发布。

## 目录约定

```text
registry/submissions/
└─ <plugin-id>/
   └─ <version>/
      └─ <plugin-id>-<version>.zip    # 恰好一个 ZIP
```

- `<plugin-id>` / `<version>` 必须与 ZIP 根清单 `harness-plugin.json` 的 `id` / `version` 完全一致。
- ZIP 根目录必须包含清单和作者签名 `plugin.sig.json`（市场提交必须签名）。
- 不要在提交里放私钥、`keys/`、构建产物以外的临时文件。

## 提交前自检

```powershell
go run ./cmd/submissioncheck `
  -submissions registry/submissions `
  -index registry/index.json `
  -keys registry/trust/index.keys
```

工具只做只读检查，不会安装或运行插件：

- ZIP 条目安全（路径穿越、符号链接、重复条目）与数量/大小/压缩比限额
- 清单严格解析、`mcp` 路径与权限白名单
- 清单 Ed25519 验签，输出作者公钥指纹
- 目录 ID/版本与清单一致性、跨目录重复提交
- 与已上架索引比对：同版本不得重复上架；同 ID 发布者公钥变化会被拒绝，需要维护者显式确认
- `-keys` 提供时校验官方索引签名

CI 会对每个 PR 运行同一工具，并产出 `submission-report.json` 工件。

## 审核与发布

1. 维护者在待审队列查看检查结果、权限声明、发布者指纹与版本差异。
2. 通过：合并 PR → 插件包上传 GitHub Release → 重建并签名 `index.json`（国内镜像暂缓，新 Gitee 镜像仓库建立后恢复；客户端当前已关闭镜像回退）。
3. 拒绝或要求修改：维护者在 PR 留下模板化评论。

发布者变更、yank 与下架都由维护者在控制台记录到审计日志。
