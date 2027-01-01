import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

void main() {
  final source = File('lib/screens/player_screen.dart').readAsStringSync();

  test('主播放、预取和重解析统一使用当前配置的通道', () {
    final start = source.indexOf('Future<void> _openEpisode(');
    final end = source.indexOf('Future<void> _playStream(', start);
    final body = source.substring(start, end);
    expect(body, contains('if (playbackStopsLookup(e)) rethrow;'));
    expect(body, contains('await api.resolvePlaybackWeb('));
    expect(body, isNot(contains('await api.resolvePlayback(')));

    final prefetchStart = source.indexOf('Future<void> _prefetchEpisode(');
    final prefetchEnd = source.indexOf(
      'void _prefetchNextDanmaku(',
      prefetchStart,
    );
    expect(
      source.substring(prefetchStart, prefetchEnd),
      isNot(contains('api.resolvePlayback(')),
    );
    final retryStart = source.indexOf('Future<bool> _tryReResolve()');
    final retryEnd = source.indexOf(
      'void _cancelQualityUpgradeProbe()',
      retryStart,
    );
    expect(
      source.substring(retryStart, retryEnd),
      isNot(contains('api.resolvePlayback(')),
    );
  });

  test('两种错误面板共用重试入口，并在重新打开前使预取失效', () {
    final start = source.indexOf('Future<void> _retryCurrentEpisode()');
    final end = source.indexOf('Widget _buildLoadError(', start);
    final body = source.substring(start, end);
    expect(body, contains('error == null && _playbackFailure == null'));
    // 2027-01-01：门禁从「访问限制一律不给重试」改为「只有需要登录不给」；
    // 通道级错误先自愈（重置设备 + 清通道失败状态）再重开，冷却窗口内普通重试。
    expect(body, contains('retryOffered(error)'));
    expect(body, contains('retryNeedsSelfHeal(error)'));
    expect(body, contains('_selfHealCooldown.ready'));
    expect(body, contains('await _selfHealBeforeRetry();'));
    expect(body, isNot(contains('playbackNeedsAccess(error)')));
    expect(body, contains('manual: true, retry: true'));
    expect(source, contains('onPressed: _retryCurrentEpisode'));
    expect(source, contains('onRetry: _retryCurrentEpisode'));
    expect(source, contains('if (retryOffered(e))'));

    // 自愈先盖住错误面板再重置设备：按钮点不到，天然防重入。
    final healStart = body.indexOf('Future<void> _selfHealBeforeRetry()');
    expect(healStart, greaterThan(0));
    final heal = body.substring(healStart);
    // 两个锚点都必须真实存在：indexOf 找不到时返回 -1，直接比大小会让
    // 「_loadError = null 被删掉」以 -1 < resetAt 假通过。
    final clearAt = heal.indexOf('_loadError = null;');
    final resetAt = heal.indexOf('await api.resetDevice();');
    expect(clearAt, greaterThanOrEqualTo(0), reason: '自愈必须先清 _loadError');
    expect(resetAt, greaterThanOrEqualTo(0));
    expect(clearAt, lessThan(resetAt));
    expect(heal, contains("'正在重置设备并恢复播放通道…'"));
    // 重置失败只记日志，不中断随后的普通重试。
    expect(heal, contains("'重置设备失败，改为普通重试"));

    final open = source.substring(
      source.indexOf('Future<void> _openEpisode('),
      start,
    );
    expect(
      open.indexOf('_prefetchGeneration++'),
      lessThan(open.indexOf('await')),
    );
    expect(open, contains('await api.restoreMissingPlaybackProfile();'));
  });

  test('取流失败保留诊断，随机播放和下载沿用同一通道', () {
    expect(source, contains(r'${errorLogText(e)}'));

    final feed = File('lib/screens/random_feed_screen.dart').readAsStringSync();
    expect(feed, contains(r'取流失败：${errorLogText(e)}'));
    expect(feed, isNot(contains('api.resolvePlayback(episodeId)')));

    final download = File('lib/core/download_service.dart').readAsStringSync();
    expect(download, contains('api.resolvePlaybackWeb('));
    expect(download, isNot(contains('api.resolvePlayback(ep.id)')));
  });
}
