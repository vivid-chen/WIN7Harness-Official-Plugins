# asr-vosk

本地离线中文语音转写插件（MCP stdio）：用 Vosk 小模型把 WAV 录音转成文字。

## 构建

```powershell
powershell -File fetch.ps1   # 下载 Vosk win32 DLL 与中文小模型到 vendor/（不进仓库）
powershell -File build.ps1   # 产出 out\asr-vosk-0.1.0.zip
```

`vendor/` 与 `out/` 都已加入 `.gitignore`。安装时在「扩展与插件 → 已装插件」选这个 ZIP。

## 为什么固定 386 构建

`vosk_recognizer_new` 的第二个参数是 `float`。Windows amd64 调用约定要求它走 XMM
寄存器，而 Go 的 `syscall` 只能传整数；386 下参数全部走栈，float 的位模式正好就是
栈上的 4 字节。因此插件构建为 32 位：Win7 x86 原生运行，Win7 x64 通过 WOW64 运行。

## 设置

| 键 | 说明 |
| :--- | :--- |
| `model_dir` | 可选，指向更大的 Vosk 中文模型；留空用随包的 `model/` |
