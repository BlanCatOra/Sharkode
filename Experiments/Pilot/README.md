# Sharkode Pilot

Pilot 集成在 [Mac Host](../../Mac/Pilot/) 中。手机负责传音，Mac 负责听写、理解指令、定位窗口和执行操作。Windows 暂不支持 Pilot。

## 自建与使用

1. 按[构建指南](../../README.md#build)编译客户端。配置自有网关、设备配对、TLS 和语音服务，替换示例域名及签名配置。社区快照未附带在用的服务凭据。
2. 在 Mac 的连接与隐私设置中允许 Pilot，配置自己的兼容模型接口，检查屏幕录制和辅助功能权限。需要看图时使用支持图像输入的模型。
3. 手机直连 Mac 主屏幕后，打开语音控制，选择 Pilot，按住说话，松手执行。手机入口与 Skydive 共用 `SkydiveProOnly`。自建管理员可以在权益策略中配置。
4. 建议先在无敏感内容的测试窗口试用。语音会送往配置的听写服务，窗口画面、指令及可见文字可能发送给模型服务。实际点击和输入会改变电脑内容，操作前请检查目标。退出 Pilot 可停止后续操作。

## 语音操作与等待提示

- 试着说「先点设置，然后再点外观」。目标明确时按顺序在本机查找控件。遇到重名或找不到下一步时，模型接手剩余指令。输入、发送、删除等操作不走这条连续点击路径。
- 刚完成搜索后，45 秒内可以在同一窗口说「不对，我说的是……」并给出新词。说「点它右边那个」时，模型会参考上次点击目标在当前画面中的位置。
- 手机连接期间，虚拟光标会留在屏幕上。处理任务时光环转动，点击后显示波纹。关闭 Pilot 或断开连接后光标消失。开启系统「减弱动态效果」会减少动画。
- 如果模型超过 3 秒没有给出可执行动作，状态栏会提示正在等待模型。桌面规划与重试共用 10 秒无进展时限，成功执行动作后重新计时。较慢的请求可能超时，已执行的步骤不会自动重放。多步任务总时长可以超过 10 秒。
- 在 Mac 控制台按分类 `PilotTiming` 筛选各阶段耗时。记录只包含固定阶段名和毫秒数。

## 本机回归

在装有 Xcode 的 Mac 上，将已校验的 Sparkle 2.10.1 框架放在 `ThirdParty/Sparkle.framework`，然后从仓库根目录运行以下命令。独立测试脚本直接调用 swiftc，不会自动下载 SwiftPM 依赖。测试使用本机模拟响应、临时应用窗口和合成数据，无需真实模型密钥。

```sh
bash Tools/build-peer.sh
python3 Tests/Pilot/run.py --live
```

[窗口命中](../../Mac/Pilot/Window.swift)和[多步执行](../../Mac/Pilot/DesktopLoop.swift)分别处理可操作窗口与剩余任务。真实应用的版本、布局和模型输出仍会影响执行结果。

## English

Pilot runs inside the Mac host. Build the clients, configure your own gateway, speech service and model endpoint, and grant the host Accessibility and Screen Recording access. Connect directly to the main display and choose Pilot in the phone voice controls. The phone checks the shared `SkydiveProOnly` setting. Speech, screen content and instructions may reach your chosen providers. Use non-sensitive test windows. For the standalone tests above, place a verified copy of Sparkle 2.10.1 at `ThirdParty/Sparkle.framework`. The script calls swiftc directly and uses synthetic responses without model credentials.
