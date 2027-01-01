/// 播放器「重试」的自愈决策（纯逻辑，player_screen 执行动作）。
///
/// 背景（2027-01-01 用户反馈）：播放通道全挂时，原地反复点「重试」无效，必须
/// 「重启应用 + 重置设备」才恢复。原因有三：v5 熔断器连续失败 3 次后短路 10
/// 分钟（纯进程内存，重试不清、重启才清）；「重置设备」只换 SDK 的匿名设备，
/// v5 通道另有独立设备与会话从不轮换；匿名上限/设备被拒这类错误此前干脆不
/// 显示重试按钮。这里把「哪些错误该先自愈」和「多久能再自愈一次」抽成可单测
/// 的纯函数；动作本身（resetDevice / warmup / 重开）由 player_screen 执行，
/// Go 侧 `resetDevice` 负责清熔断与进程内缓存、轮换两套匿名设备身份。
library;

import 'aqua_error.dart';

/// 这次的「重试」要不要先自愈（重置设备 + 清通道失败状态）再重新取流。
///
/// 只对**通道级**错误为真：取流空响应/熔断（PLAYBACK_UNAVAILABLE）、源站封锁、
/// 匿名上限、设备被拒、要求验证、限流——换一台设备 + 清掉进程内失败状态才有
/// 恢复机会。网络异常、内容下架、转码失败与设备无关，重置只会白耗设备注册
/// 配额（注册接口有 IP 级限制）。
bool retryNeedsSelfHeal(Object? error) =>
    error is AquaException &&
    switch (error.code) {
      AquaCode.playbackUnavailable ||
      AquaCode.sourceBlocked ||
      AquaCode.anonymousLimited ||
      AquaCode.deviceRejected ||
      AquaCode.challengeRequired ||
      AquaCode.rateLimited => true,
      _ => false,
    };

/// 错误面板要不要给「重试」按钮。
///
/// 只有「需要登录」类不给（AUTHENTICATION_REQUIRED / WEB_LOGIN_REQUIRED）：那是
/// 账号问题，重试与重置设备都无意义。其余一律给——匿名上限 / 设备被拒 / 要求
/// 验证自 2027-01-01 起也显示，点下去走 [retryNeedsSelfHeal] 的自愈重试。
bool retryOffered(Object? error) =>
    error is! AquaException ||
    (error.code != AquaCode.authenticationRequired &&
        error.code != AquaCode.webLoginRequired);

/// 两次自愈重试之间的最小间隔。
///
/// 一次自愈 = SDK 注册一台新设备 + v5 通道轮换设备与会话；冷却窗口内再点
/// 「重试」只做普通重试，防止连点把注册配额打光。取 20s：覆盖「自愈 → 取流
/// 失败 → 再点」的最短人工间隔，两次自愈至少隔这么久。
class SelfHealCooldown {
  SelfHealCooldown({
    this.window = const Duration(seconds: 20),
    DateTime Function()? now,
  }) : _now = now ?? DateTime.now;

  final Duration window;
  final DateTime Function() _now;
  DateTime? _lastAt;

  /// 距上次自愈是否已过冷却窗口（从未自愈过也算就绪）。
  bool get ready => remaining == Duration.zero;

  /// 距离可以再次自愈还差多久；现在就可以时为零。
  Duration get remaining {
    final last = _lastAt;
    if (last == null) return Duration.zero;
    final left = window - _now().difference(last);
    return left.isNegative ? Duration.zero : left;
  }

  /// 记一次自愈（冷却从此刻起算）。
  void mark() => _lastAt = _now();
}
