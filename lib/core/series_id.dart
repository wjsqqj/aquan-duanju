/// 红果 seriesId 合法性判定。
///
/// 规则与 Go SDK `validID`（`sdk/catalog.go:252-262`）逐字对齐：长度 4–25，
/// 且每个字符都是 `0-9`。历史 key（如 `xifan:...` / `sourceKey:itemId`）
/// 不是合法红果 id，送进详情接口只会得到裸错误 → `UNKNOWN`。
///
/// 纯函数、无 Flutter 依赖：详情页守卫、历史导入过滤与单测共用同一口径。
bool isHongguoSeriesId(String id) {
  final length = id.length;
  if (length < 4 || length > 25) return false;
  for (var i = 0; i < length; i++) {
    final codeUnit = id.codeUnitAt(i);
    if (codeUnit < 0x30 || codeUnit > 0x39) return false;
  }
  return true;
}
