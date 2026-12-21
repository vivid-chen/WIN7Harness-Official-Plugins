# Hash Verify 插件

生成与校验 SHA256 清单，用于内网分发文件的完整性 / 防篡改检查。

## 工具

| 工具 | 参数 | 作用 |
| :--- | :--- | :--- |
| `hash_make` | `paths[]`、`output?` | 为文件/目录（递归）生成 `sha256sum` 兼容清单 |
| `hash_check` | `manifest`、`base_dir?` | 按清单校验，输出通过 / 不匹配 / 缺失 |
| `hash_file` | `path` | 单个文件的 SHA256 与大小 |

说明：清单条目相对输入路径的父目录；`hash_check` 默认以清单所在目录为基准，也支持清单里的绝对路径。文件上限 20 万个。

## 构建

```powershell
cd plugins\hash-verify
.\build.ps1
```

## 安装

应用 → 图标轨「扩展与插件」→「已安装插件」→ 选择 `hash-verify-0.1.0.zip`。

## 许可

MIT，仅使用 Go 标准库。
