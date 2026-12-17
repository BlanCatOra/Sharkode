<a id="top"></a>

![Sharkode Community · 让你千里外的声音拥有一双手](docs/images/cover.png)

<p align="center">
  <strong><a href="https://sharkode.cn/">访问官网 ↗</a></strong>　·　
  <a href="#start">快速开始</a>　·　
  <a href="README.en.md">English</a>　·　
  <a href="CONTRIBUTING.md">参与项目</a>
</p>

<p align="center">
  <a href="#experience">使用场景</a>　·　
  <a href="#architecture">系统架构</a>　·　
  <a href="#first-frame">连接过程</a>　·　
  <a href="#build">客户端构建</a>　·　
  <a href="#source">源码地图</a>　·　
  <a href="#credits">致谢</a>　·　
  <a href="#contact">联系作者</a>
</p>

# Sharkode Community

源码仓库　[GitHub](https://github.com/challmy/Sharkode)　·　[Gitee 码云](https://gitee.com/tyro-ch/sharkode-community)

**用手机接手 Mac 和 Windows 上的 AI 编程任务。** Codex 或 Cursor 停下来等你确认时，点开提醒，回到原来的窗口。按住说一句「保留旧接口，先跑一遍测试」，松手校对后发送。代码和会话都留在电脑上。

> **仅限个人非商业使用** · 允许自行编译、修改和部署自用。商用须事先取得[书面授权](LICENSE.md)。服务地址与签名配置已替换为占位符，完整远控需要[配置自己的环境](#configure)。

<a id="experience"></a>

## 从一条提醒回到工作现场

![语音草稿与虚拟键盘、触摸板](docs/images/input.png)

**临时改一句话**　按住说话，松手检查草稿。要改变量名或路径时，切到虚拟键盘，用触摸板定位光标。

![切换窗口和显示器，以及向电脑传送附件](docs/images/workspace.png)

**换个视角**　只看 Codex 或 Cursor，或者切到整块桌面和另一台显示器。需要补一份文件时，从手机选好附件传到电脑。

![同一个任务在灵动岛显示运行中，完成后在锁屏显示结果](docs/images/activity.png)

**等任务完成**　关注窗口后，可以接收回答、审批和完成提醒。上图取自 Apple 端演示画面，展示了实时活动的两种状态。

任务识别能力随电脑端应用及其版本变化。通知、语音和实时活动需要相应的服务与系统权限。

<a id="architecture"></a>

## 系统架构

![手机和平板与电脑通过 WebRTC 直连，Cloud 负责账号、配对和信令，并在允许时中转画面](docs/images/architecture.png)

**谁负责建立连接？** [Cloud](Cloud/) 验证账号与设备关系，帮助两端交换连接信息。[Peer](Peer/) 使用 WebRTC 和 ICE 探测可用路径，借助 [STUN](Peer/cmd/stun/) 发现公网映射。STUN 不转发桌面画面。

**谁负责传输画面？** [Mac](Mac/) 或 [Windows](Windows/) 采集窗口与显示器。直连可用时，两端直接传输画面。网络受限且策略允许时，[画面中转服务](Cloud/preview.go) 可以接手。画面和操作指令可走不同路径。

<a id="first-frame"></a>

## 从连接到首帧

![自动模式优先尝试直连，允许中转时可先显示中转画面，收到有效直连帧后再切换](docs/images/handoff.png)

在连接卡里看到某一条线路可用，和在屏幕上看到第一帧，是两个时间点。排查等待时间时，可以沿着下面三步读代码。

1. **找路** · [线路探测](Peer/connection_progress.go) 区分局域网、IPv6、IPv4 NAT 穿透和虚拟网络。实际参与探测的线路由网络环境决定。
2. **出画** · [Apple 画面调度](Shared/PeerPreview.swift) 和 [Android 直连预览](Android/src/cn/sharkode/mobile/DirectPreview.java) 处理直连、等待和恢复。中转受限时会遵守服务端策略。
3. **接手** · 直连恢复后，以有效画面作为切换依据。若连接已经建立但画面仍慢，可以继续看 [视频组帧](Peer/video.go) 和 [Android 解码](Android/src/cn/sharkode/mobile/VideoDecoder.java)。

<a id="start"></a>

## 快速开始

直接体验产品，请到 [Sharkode 官网](https://sharkode.cn/)。想研究连接逻辑，准备 **Go 1.26.2**，克隆仓库后运行两项测试，无需手机或账号。

```sh
git clone https://github.com/challmy/Sharkode.git
cd Sharkode
(cd Peer && go test -count=1 -v -run '^TestConnection(Progress|Kinds)$' .)
```

看到 `PASS` 表示连接进度与线路分类测试通过。国内也可以从 [Gitee](https://gitee.com/tyro-ch/sharkode-community) 克隆。

接下来，在仓库根目录启动使用临时数据目录的本地网关。

```sh
cd Cloud
PULSE_STATE="$(mktemp -d)" go run .
```

在另一个终端检查服务。

```sh
curl -i http://127.0.0.1:48700/health
```

收到 **HTTP 204** 表示网关正常响应。管理服务监听本机 `127.0.0.1:48701`。这一步不需要手机，也不会完成设备配对。每次执行上面的启动命令都会新建临时目录。

<details>
<summary><strong>运行 Cloud、Peer 和 Windows 模块测试</strong></summary>

回到仓库根目录，依次运行。

```sh
(cd Cloud && go test ./...)
(cd Peer && go test ./...)
(cd Windows && go test ./...)
```

</details>

<a id="build"></a>

## 客户端构建

[Apple 平台](#apple)　·　[Android](#android)　·　[Windows](#windows)　·　[接入自建服务](#configure)

<a id="apple"></a>

### iPhone、iPad 与 Mac

在装有 Xcode、XcodeGen 和 Go 的 Mac 上运行。

```sh
bash Tools/build-peer.sh
python3 Tools/apple-project.py
open PulseLink.xcodeproj
```

选用 `PulseLink` 构建移动端，或用 `PulseLink Host` 构建 Mac 被控端。[工程生成脚本](Tools/apple-project.py) 默认通过 SwiftPM 解析 Sparkle 2.10.1，也可在生成前将自行校验的同版本框架放入 `ThirdParty/Sparkle.framework`。

真机运行需配置自己的开发团队、应用标识和能力。Mac 端还需获得屏幕录制、辅助功能等系统授权。

<a id="android"></a>

### Android

准备 JDK 21、Android SDK 35、Build Tools 35.0.0、NDK r27c 和本地调试 keystore。设置 `ANDROID_HOME` 与 `ANDROID_NDK_HOME` 后，按 [Peer 模块](Peer/go.mod) 锁定的版本安装工具。

```sh
mobile=$(cd Peer && go list -m -f '{{.Version}}' golang.org/x/mobile)
go install "golang.org/x/mobile/cmd/gomobile@$mobile"
go install "golang.org/x/mobile/cmd/gobind@$mobile"
bash Android/build-preview.sh
```

Android 客户端内置 [Tailscale](https://github.com/tailscale/tailscale) `tsnet` 节点：在“设置 → 内置 Tailscale”中通过 Auth Key 或浏览器登录加入自己的 tailnet，应用内即可建立“Tailscale 虚拟网络直连”，不需要安装系统 Tailscale，也不会占用系统 VPN 槽位。连接后可选择 Exit Node（含是否允许访问其局域网）、接受子网路由、查看已学习网段与 tailnet 设备列表，并按 MagicDNS 名称解析地址；这些能力仅作用于应用内嵌 socket，不改变系统网络。登录状态与路由偏好保存在应用私有数据目录，退出登录时会清除节点状态。

在 `build/android-preview/` 查看 arm64 调试包。仓库只附带预览构建流程。

<a id="windows"></a>

### Windows

```sh
mkdir -p build
(cd Windows && GOOS=windows GOARCH=amd64 go build -o ../build/host.exe .)
```

这条命令生成 x64 主程序。运行所需的 WebView2 和视频助手需要另行准备，详见 [Windows 窗口采集](Windows/window_windows.go)。

<a id="configure"></a>

### 接入自建服务

先找到服务地址、下载校验规则与更新公钥占位符。

```sh
git grep -n -E 'example[.]invalid|gateway.*example.*invalid|192[.]0[.]2[.]45|REPLACE_WITH_OWN'
```

- **网络** · 配置自己的网关域名、TLS、直连发现和 STUN 服务，同步客户端地址与下载校验规则。
- **身份与更新** · 使用自己的应用标识和更新签名密钥。保留绑定、权限和签名校验。仓库中的 Apple 根证书用于验证签名。
- **可选服务** · 按需配置登录、邮件、推送、语音和支付。商品编号与运营数据均为示例，私钥与服务凭据请放在仓库外。

此快照不附带官方账号、用户数据、生产密钥和发布流水线。自建环境中的远程配对、推送和支付尚未完成端到端验收。

<a id="source"></a>

## 源码地图

| 从哪里开始 | 关键入口 |
| --- | --- |
| Apple 移动端 | [主界面](Phone/PhoneApp.swift) · [状态管理](Phone/PhoneModel.swift) · [小组件](Widgets/) · [实时活动](LiveActivity/) |
| Android 移动端 | [主界面](Android/src/cn/sharkode/mobile/Main.java) · [连接卡](Android/src/cn/sharkode/mobile/ConnectionCard.java) · [画面计时](Android/src/cn/sharkode/mobile/VideoDeliveryClock.java) |
| 电脑被控端 | [Mac Host](Mac/Host.swift) · [Mac 桌面](Mac/Desktop.swift) · [Windows](Windows/) · [Pilot](Experiments/Pilot/) |
| 连接与协议 | [Peer](Peer/peer.go) · [ICE](Peer/pionice/) · [Apple 共享协议](Shared/Protocol.swift) |
| 云端与管理 | [网关](Cloud/main.go) · [任务提醒](Cloud/task_watch.go) · [管理接口](Cloud/admin.go) · [后台界面资源](Web/console-kit/) |

<a id="credits"></a>

## 致谢

封面右侧的鲨鱼来自应用实际运行的 ASCII 场景。沿着这几条链接，可以从画面找到背后的人和代码。

| 项目 | 在 Sharkode 中的用途 |
| --- | --- |
| [ASCII Sharks](https://github.com/stackedlol/ascii-sharks) · drewdi | 鲨鱼游动模拟与字符渲染。我们调整了鱼种、网格密度和暂停行为。[场景源码](ThirdParty/SharkScene/scene.ts) · [来源与固定版本](ThirdParty/SharkScene/SOURCE.md) · [MIT](ThirdParty/SharkScene/LICENSE) |
| [DistortionWavesKit](https://github.com/Jakubantalik/Libraries.dev) · Jakub Antalik | Apple 端的光波转场与折射。[SwiftUI 与 Metal 源码](ThirdParty/DistortionWavesKit/Sources/DistortionWavesKit/) · [MIT](ThirdParty/DistortionWavesKit/LICENSE) |
| [Liquid Glass UI](https://liquidglass.onemorethink.dev/) | 玻璃质感和交互设计参考，尤其是 [Sweep](https://liquidglass.onemorethink.dev/docs/sweep) 与 [Action Button](https://liquidglass.onemorethink.dev/docs/action-button)。 |
| [Pion WebRTC](https://github.com/pion/webrtc) · [Pion ICE](https://github.com/pion/ice) | 支持跨平台实时连接与路径探测。[依赖声明](ThirdParty/Peer-NOTICES.txt) · [ICE 许可](Peer/pionice/LICENSE) |
| [Sparkle](https://github.com/sparkle-project/Sparkle) | macOS 应用更新。[许可文件](ThirdParty/Sparkle-LICENSE) |
| [Tailscale](https://github.com/tailscale/tailscale) · tsnet | Android 应用内嵌 tailnet 节点，不占用系统 VPN 槽位。[依赖声明](ThirdParty/Peer-NOTICES.txt) · [BSD-3-Clause](https://github.com/tailscale/tailscale/blob/main/LICENSE) |
| [Apache ECharts](https://github.com/apache/echarts) · [Tom Select](https://github.com/orchidjs/tom-select) | 管理后台的趋势图和筛选控件。[第三方资源与许可](Web/console-kit/vendor/) |

<a id="contact"></a>

## 联系作者

[![给 TYRO 写信 · chtyro@icloud.com](docs/images/contact.png)](mailto:chtyro@icloud.com)

**TYRO**　·　[chtyro@icloud.com](mailto:chtyro@icloud.com)　·　[个人使用与商业授权](LICENSE.md)

反馈连接问题时，请附上两端版本、网络类型和复现步骤。截图请先遮挡账号、配对码、令牌及私人窗口内容。

## 参与项目

[![GitHub Stars](https://img.shields.io/github/stars/challmy/Sharkode?style=flat-square&color=c53816&label=GitHub%20Stars)](https://github.com/challmy/Sharkode/stargazers)

如果 Sharkode 帮你在离开电脑后完成了一件事，欢迎点个 Star，也欢迎告诉我们你用它做了什么。

[反馈问题](https://github.com/challmy/Sharkode/issues/new/choose)　·　[参与指南](CONTRIBUTING.md)　·　[变更记录](CHANGELOG.md)　·　[回到顶部 ↑](#top)
