# Image Tools 插件

图片处理工具集，纯 Go，无需 ImageMagick 或 Office。

## 工具

| 工具 | 参数 | 作用 |
| :--- | :--- | :--- |
| `image_info` | `path` | 单个图片的格式/尺寸/大小；传目录则列出其中所有图片 |
| `image_convert` | `input`、`output`、`quality?` | 转换格式（按输出扩展名：png / jpg / gif / bmp） |
| `image_resize` | `input`、`output`、`width?`、`height?`、`percent?`、`keep_aspect?` | 高质量缩放（CatmullRom） |
| `image_compress` | `input`、`output`、`quality?` | JPEG 重编码 / PNG 最优压缩 |
| `image_batch` | `dir`、`output_dir`、`op`、`width?`、`height?`、`percent?`、`format?`、`quality?` | 批量 resize / convert / compress |

安全限制：单文件 ≤ 64 MB；解码后像素数 ≤ 8000 万（防压缩炸弹）；输出不允许覆盖输入。

## 构建

```powershell
cd plugins\image-tools
.\build.ps1
```

## 安装

应用 → 图标轨「扩展与插件」→「已安装插件」→ 选择 `image-tools-0.1.0.zip`。

## 许可

MIT。依赖 [golang.org/x/image](https://pkg.go.dev/golang.org/x/image)（BSD-3-Clause）。
