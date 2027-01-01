# OPENwebKTV TV（Android TV）

可从 [GitHub Releases](https://github.com/wzmwayne/OPENwebKTV/releases/latest) 下载预编译的 `OpenWebKTV-TV.apk`。

一个极简 Android TV 客户端：扫描局域网中的 OPENwebKTV 服务端，列表展示后按遥控器 OK 键通过 WebView 打开该服务端的 MV 端。

## 功能

- 自动枚举当前设备所在 IPv4 /24 局域网地址（site-local 地址）；
- 并发探测 `http://<ip>:6780/healthz`，默认服务端端口为 **6780**；
- 按 IP 排序显示存活服务端；
- 遥控器方向键选择，按 OK / 确认键打开 `http://<ip>:6780/mv/`；
- “重新扫描”按钮或遥控器菜单键重新扫描；
- WebView 打开硬件加速、JavaScript、DOM Storage、自动播放和非安全 HTTP 支持；
- 无第三方依赖，直接使用 Android SDK API 23+。

## 构建

需要：

- JDK 11 或更新版本（javac / keytool / java）；
- Android SDK Build-Tools 34.0.0；
- Android SDK Platform 34（需要 `platforms/android-34/android.jar`）；
- python3（打包 classes.dex）。

```bash
export ANDROID_SDK_ROOT=/path/to/android-sdk
./build-apk.sh
```

脚本默认读取：

- `$ANDROID_SDK_ROOT/build-tools/34.0.0/`
- `$ANDROID_SDK_ROOT/platforms/android-34/android.jar`

也可用 `BUILD_TOOLS`、`ANDROID_JAR` 覆盖路径。产物：`dist/OpenWebKTV-TV.apk`（debug 签名，可直接 sideload）。

## 使用

1. 将 APK 安装到 Android TV（开启“未知来源”）：
   ```bash
   adb install -r dist/OpenWebKTV-TV.apk
   ```
2. 启动 `OPENwebKTV TV`；
3. 等待扫描结果出现，用方向键选择服务端；
4. 按 OK / 确认键打开对应服务端的 `/mv/`；按返回键回到服务器列表。

## 说明

- 服务端需与 Android TV 在同一个 /24 局域网内，且使用默认 `OWK_ADDR` 端口 `6780`。
- 扫描通过 `INTERNET` 权限进行本地 HTTP 探测，不依赖 mDNS/NSD。
- WebView 加载本地 HTTP 页面需要 `usesCleartextTraffic=true`（已在 Manifest 中开启）。
- 服务端不存在时不会显示；若电视与服务器之间有 VLAN 或客户端隔离，广播/单播扫描可能找不到。
- 本项目源代码遵守仓库根目录的 AGPL-3.0 许可。
