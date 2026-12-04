package sign

import (
	"os"
	"strconv"
)

// v5DeviceStatus 是 x-medusa 明文字段 21（客户端设备状态）。2026-11-23 起
// 服务端会拒绝模拟器状态值 377（HTTP 200 + 0 字节）。
//
// 2026-12-03 起 312 也被拒（详情接口回 code 110001，取流回空），真机值与
// 官方 .so 的输出都是 369，故默认改为 369（本次 P12 修订）。诊断时可用
// 环境变量 HONGGUO_V5_STATUS 覆盖，便于服务端再次变更时逐值验证。
func v5DeviceStatus() int {
	if raw := os.Getenv("HONGGUO_V5_STATUS"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			return v
		}
	}
	return 369
}
