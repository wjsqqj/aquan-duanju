import 'package:flutter_test/flutter_test.dart';
import 'package:aquan_duanju/core/aqua_error.dart';
import 'package:aquan_duanju/core/playback_recovery.dart';
import 'package:aquan_duanju/core/playback_self_heal.dart';

AquaException _error(String code) =>
    AquaException(code: code, message: code, retryable: false);

void main() {
  group('retryNeedsSelfHeal', () {
    test('通道级错误先自愈：空响应/熔断、源站封锁、匿名上限、设备被拒、要求验证、限流', () {
      for (final code in [
        AquaCode.playbackUnavailable,
        AquaCode.sourceBlocked,
        AquaCode.anonymousLimited,
        AquaCode.deviceRejected,
        AquaCode.challengeRequired,
        AquaCode.rateLimited,
      ]) {
        expect(retryNeedsSelfHeal(_error(code)), isTrue, reason: code);
      }
    });

    test('非通道级错误只做普通重试：网络、内容下架、转码失败、需要登录、参数', () {
      for (final code in [
        AquaCode.transport,
        AquaCode.contentUnavailable,
        AquaCode.bytevc2Failed,
        AquaCode.bytevc2Timeout,
        AquaCode.authenticationRequired,
        AquaCode.webLoginRequired,
        AquaCode.profileNotFound,
        AquaCode.paramInvalid,
        AquaCode.unknown,
      ]) {
        expect(retryNeedsSelfHeal(_error(code)), isFalse, reason: code);
      }
    });

    test('流失败（非取流阶段）与编程错误不自愈', () {
      expect(retryNeedsSelfHeal(null), isFalse);
      expect(retryNeedsSelfHeal(StateError('x')), isFalse);
    });
  });

  group('retryOffered', () {
    test('只有「需要登录」类不给重试按钮', () {
      expect(retryOffered(_error(AquaCode.authenticationRequired)), isFalse);
      expect(retryOffered(_error(AquaCode.webLoginRequired)), isFalse);
      // 此前不显示按钮的三类现在显示：点下去走自愈重试。
      for (final code in [
        AquaCode.anonymousLimited,
        AquaCode.deviceRejected,
        AquaCode.challengeRequired,
      ]) {
        expect(retryOffered(_error(code)), isTrue, reason: code);
      }
      expect(retryOffered(_error(AquaCode.playbackUnavailable)), isTrue);
      expect(retryOffered(_error(AquaCode.transport)), isTrue);
      expect(retryOffered(StateError('x')), isTrue);
    });
  });

  group('SelfHealCooldown', () {
    test('从未自愈过即可自愈；自愈后窗口内不就绪，过窗即恢复', () {
      var now = DateTime(2027, 1, 1, 12);
      final cooldown = SelfHealCooldown(now: () => now);
      expect(cooldown.ready, isTrue);
      expect(cooldown.remaining, Duration.zero);

      cooldown.mark();
      expect(cooldown.ready, isFalse);
      expect(cooldown.remaining, const Duration(seconds: 20));

      now = now.add(const Duration(seconds: 19));
      expect(cooldown.ready, isFalse);
      expect(cooldown.remaining, const Duration(seconds: 1));

      now = now.add(const Duration(seconds: 1));
      expect(cooldown.ready, isTrue);
      expect(cooldown.remaining, Duration.zero);

      now = now.add(const Duration(minutes: 5));
      expect(cooldown.remaining, Duration.zero);
    });
  });

  group('文案与自愈决策对齐', () {
    test('播放器里明示「点重试会重置设备」的错误，重试确实走自愈', () {
      // playbackLoadErrorText 对这四类承诺「点重试会重置设备后重试」；
      // 若 retryNeedsSelfHeal / retryOffered 不再覆盖它们，文案就在说谎。
      for (final code in [
        AquaCode.playbackUnavailable,
        AquaCode.anonymousLimited,
        AquaCode.deviceRejected,
        AquaCode.challengeRequired,
      ]) {
        final text = playbackLoadErrorText(_error(code));
        expect(text, contains('重试'), reason: code);
        expect(retryNeedsSelfHeal(_error(code)), isTrue, reason: code);
        expect(retryOffered(_error(code)), isTrue, reason: code);
      }
    });
  });
}
