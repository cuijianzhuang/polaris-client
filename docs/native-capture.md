# 原生抓屏设计（ScreenCaptureKit / DXGI）

状态：P1（Windows DXGI）实现中；P2（macOS SCK）、P3（进程内硬编）未开工。

## 为什么

现有抓屏走 ffmpeg 外挂（gdigrab / avfoundation / x11grab）：

- gdigrab 帧率不稳、CPU 高，静态画面也全量重抓；
- avfoundation 拿不到副屏原点/尺寸，多屏鼠标坐标靠猜；
- 抓屏失败的诊断全靠 ffmpeg stderr 猜测。

RustDesk 的做法是原生抓屏（DXGI / ScreenCaptureKit / X11）+
进程内编码。我们分三期，每期独立验收、失败自动回退上一期：

| 期 | 内容 | 验收 |
|---|---|---|
| P1 | Windows DXGI Desktop Duplication 抓帧，BGRA 原始帧经管道喂现有 ffmpeg 编码 | Win 被控出画、帧率/CPU 对比 gdigrab、切屏/切档/安全桌面不回归 |
| P2 | macOS ScreenCaptureKit 同理替代 avfoundation | Mac 被控出画、副屏原点准确、权限提示不回归 |
| P3 | 进程内硬编（MediaFoundation / VideoToolbox），去掉 ffmpeg 外挂 | 双端出画、码率/QoS 等价、ffmpeg 内核可卸载 |

## 接口

`VideoSource`（H.264 AU 出口）不变。新增内部接口：

```go
type rawCapture interface {
    Size() (w, h int)
    // Next 返回一帧 BGRA（w*h*4）；unchanged=true 表示画面未变，
    // 调用方复用上一帧（静态画面不重抓）。
    Next(ctx context.Context) (frame []byte, unchanged bool, err error)
    Close()
}
```

`NativeSource` 组合 rawCapture + ffmpeg rawvideo 管道编码，
复用现有编码器选择、QoS 档位、多屏切换、关键帧重启语义
（与 FFmpegSource 同为「重启一轮」模型）。初始化失败
（无 DXGI、驱动不支持、权限）自动回退 FFmpegSource，
会话不因原生抓屏不可用而黑屏。

## P1 DXGI 要点

- 纯 syscall COM（d3d11.dll / dxgi.dll），无 cgo、无新依赖：
  D3D11CreateDevice → IDXGIDevice → Adapter → EnumOutputs(显示器序号)
  → IDXGIOutput1::DuplicateOutput → AcquireNextFrame。
- 帧经 staging texture 拷回系统内存（Map），逐行去 pitch 后
  写管道。后续可优化为 GPU 纹理直达编码器（P3）。
- 静态帧：AcquireNextFrame 超时 = 画面未变，复用上一帧喂
  编码器（恒定帧率输入）；脏区信息暂不利用。
- 安全桌面：Duplication 在 UAC/登录界面返回
  DXGI_ERROR_ACCESS_LOST，按现有安全桌面提示路径处理，
  回到默认桌面后重建 Duplication。
- 显示器序号与现有 Display.ID（枚举序号）一致；
  旋转屏 v1 不处理（画面可能旋转，如实记录）。
- 鼠标光标：DXGI 帧不含光标（与 gdigrab 默认一致），
  主控端本地光标即所见，不单独合成。

## 回退与开关

- 原生抓屏初始化或运行中失败 → 日志留痕 + 回退 ffmpeg 抓屏，
  同一会话内完成，不要求重连。
- 暂不加用户开关；真机验证稳定后再评估是否需要逃生口。

## 未决

- P2 SCK 需要 Objective-C 桥（purego 调 objc runtime 可行，
  RustDesk/scrap 路线）；帧格式 BGRA/CVPixelBuffer 零拷贝
  与 VideoToolbox 编码（P3）一起设计。
- P3 编码器协商（H.264 profile/level、码率控制模式）与
  现有 ffmpeg 参数对齐清单。
