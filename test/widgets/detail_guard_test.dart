// 「继续观看 → openDetail」统一入口与 DetailScreen 自守卫的 widget 回归。
// AppScope 全家桶装配沿用 home_session_resume_test 的最小桩形状；history /
// follows 用内存桩，其余 JSON store 用临时目录空库，全程不依赖真实插件 I/O。
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'package:aquan_duanju/core/aqua_api.dart';
import 'package:aquan_duanju/core/aqua_client.dart';
import 'package:aquan_duanju/core/aqua_error.dart';
import 'package:aquan_duanju/core/books/book_source_store.dart';
import 'package:aquan_duanju/core/download_service.dart';
import 'package:aquan_duanju/core/error_log.dart';
import 'package:aquan_duanju/core/last_route.dart';
import 'package:aquan_duanju/core/player/player_engine.dart';
import 'package:aquan_duanju/core/reader/reader_speech_controller.dart';
import 'package:aquan_duanju/core/sources/auto_source_manager.dart';
import 'package:aquan_duanju/core/tv/tv_mode.dart';
import 'package:aquan_duanju/screens/detail_screen.dart';
import 'package:aquan_duanju/store/stores.dart';
import 'package:aquan_duanju/widgets/common.dart';
import 'package:aquan_duanju/widgets/tv_scope.dart';

const _kId = '123456';

class _StubClient implements AquaClient {
  _StubClient({this.failGetSeries = false});

  final bool failGetSeries;
  int getSeriesCalls = 0;

  @override
  Future<dynamic> call(String method, [List<Object?> args = const []]) async {
    switch (method) {
      case 'getSeries':
        getSeriesCalls++;
        if (failGetSeries) {
          throw AquaException(
            code: AquaCode.unknown,
            message: 'invalid series ID',
            retryable: false,
            diagnostic: 'sdk: validID rejected',
          );
        }
        return <String, dynamic>{'id': _kId, 'title': '测试剧名'};
      case 'listEpisodes':
        return <String, dynamic>{'items': <Object>[]};
      default:
        return null;
    }
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => null;
}

class _FakeHistory implements HistoryStore {
  @override
  Future<void> ensureLoaded() async {}

  @override
  HistoryEntry? get(String seriesId) => null;

  @override
  List<HistoryEntry> get entries => const <HistoryEntry>[];

  @override
  dynamic noSuchMethod(Invocation invocation) => null;
}

class _FakeFollows implements FollowStore {
  @override
  Future<void> ensureLoaded() async {}

  @override
  Future<void> ackUpdate(String seriesId, int latestCount) async {}

  @override
  bool isFollowing(String seriesId) => false;

  @override
  FollowEntry? get(String seriesId) => null;

  @override
  List<FollowEntry> get entries => const <FollowEntry>[];

  @override
  dynamic noSuchMethod(Invocation invocation) => null;
}

class _StubSpeechEngine implements PlayerEngine {
  @override
  dynamic noSuchMethod(Invocation invocation) => null;
}

class _RouteProbe extends NavigatorObserver {
  Route<dynamic>? lastPushed;

  @override
  void didPush(Route<dynamic> route, Route<dynamic>? previousRoute) {
    // MaterialApp 的 home 首帧会 push "/"：只记录详情路由。
    if (route.settings.name == kRouteNameDetail) lastPushed = route;
  }
}

/// 测试按钮：把 BuildContext 交给 openDetail（与继续观看卡片 onTap 同形）。
class _EntryButton extends StatelessWidget {
  const _EntryButton({required this.onTap});

  final void Function(BuildContext context) onTap;

  @override
  Widget build(BuildContext context) => ElevatedButton(
        onPressed: () => onTap(context),
        child: const Text('继续观看'),
      );
}

class _HarnessStores {
  _HarnessStores(this.dir, this.prefs, this.api) {
    settings = SettingsStore(prefs);
    listening = ListenProgressStore(testDirectory: dir);
    history = _FakeHistory();
    follows = _FakeFollows();
    reading = ReadingProgressStore(testDirectory: dir);
    bookCache = BookChapterCache(testDirectory: dir);
    searches = SearchHistoryStore();
    playSkip = PlaySkipStore();
    downloads = DownloadService(
      store: DownloadStore(),
      baseDir: dir,
      resolver: defaultResolver(api, () => 'best'),
    );
    detailSnapshots = DetailSnapshotStore(testDirectory: dir);
    sources = SourcesStore(testDirectory: dir);
    bookSources = BookSourceStore(prefs);
    sourceHealth = SourceHealthStore(testDirectory: dir);
    marketSites = MarketSitesStore(testDirectory: dir);
    seeds = SeedStore(testDirectory: dir);
    discovery = SourceDiscoveryStore(testDirectory: dir);
    autoSource = AutoSourceManager(
      seeds: seeds,
      sources: sources,
      discovery: discovery,
      marketSites: MarketSitesStore(testDirectory: dir),
      settings: settings,
    );
    bookmarks = BookmarkStore(testDirectory: dir);
    markings = MarkingStore(testDirectory: dir);
    replaceRules = ReplaceRuleStore(testDirectory: dir);
    playbackHealth = PlaybackHealthStore(testDirectory: dir);
    cast = CastStore(testDirectory: dir);
    lives = LivesStore(testDirectory: dir);
    readerSettings = ReaderSettingsStore(testDirectory: dir);
    speech = ReaderSpeechController(
      api: api,
      store: listening,
      engine: _StubSpeechEngine(),
    );
  }

  final Directory dir;
  final SharedPreferences prefs;
  final AquaApi api;
  late final SettingsStore settings;
  late final _FakeHistory history;
  late final _FakeFollows follows;
  late final ReadingProgressStore reading;
  late final ListenProgressStore listening;
  late final BookChapterCache bookCache;
  late final SearchHistoryStore searches;
  late final PlaySkipStore playSkip;
  late final DownloadService downloads;
  late final DetailSnapshotStore detailSnapshots;
  late final SourcesStore sources;
  late final BookSourceStore bookSources;
  late final SourceHealthStore sourceHealth;
  late final MarketSitesStore marketSites;
  late final SeedStore seeds;
  late final SourceDiscoveryStore discovery;
  late final AutoSourceManager autoSource;
  late final BookmarkStore bookmarks;
  late final MarkingStore markings;
  late final ReplaceRuleStore replaceRules;
  late final PlaybackHealthStore playbackHealth;
  late final CastStore cast;
  late final LivesStore lives;
  late final ReaderSettingsStore readerSettings;
  late final ReaderSpeechController speech;

  Widget build(Widget child, {NavigatorObserver? observer}) => AppScope(
        notifier: settings,
        api: api,
        settings: settings,
        history: history,
        reading: reading,
        listening: listening,
        bookCache: bookCache,
        follows: follows,
        searches: searches,
        playSkip: playSkip,
        downloads: downloads,
        detailSnapshots: detailSnapshots,
        sources: sources,
        bookSources: bookSources,
        sourceHealth: sourceHealth,
        marketSites: marketSites,
        seeds: seeds,
        discovery: discovery,
        autoSource: autoSource,
        bookmarks: bookmarks,
        markings: markings,
        replaceRules: replaceRules,
        playbackHealth: playbackHealth,
        cast: cast,
        lives: lives,
        readerSettings: readerSettings,
        speech: speech,
        child: TvScope(
          formFactor: AppFormFactor.phone,
          child: MaterialApp(
            home: child,
            navigatorObservers: [?observer],
          ),
        ),
      );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUpAll(() {
    final messenger =
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(const MethodChannel('window_manager'), (
      call,
    ) async => null);
    messenger.setMockMessageHandler(
      'dev.flutter.pigeon.wakelock_plus_platform_interface.WakelockPlusApi.toggle',
      (message) async =>
          const StandardMessageCodec().encodeMessage(<Object?>[null]),
    );
  });

  setUp(() => ErrorLog.instance.clear());

  Future<_HarnessStores> buildHarness(_StubClient client) async {
    SharedPreferences.setMockInitialValues(const <String, Object>{});
    final prefs = await SharedPreferences.getInstance();
    final dir = Directory.systemTemp.createTempSync('aquan_detail_guard');
    addTearDown(() {
      if (dir.existsSync()) dir.deleteSync(recursive: true);
    });
    return _HarnessStores(dir, prefs, AquaApi(client));
  }

  testWidgets('继续观看统一入口：contentType / autoplay 透传且保留 RouteSettings',
      (tester) async {
    final client = _StubClient();
    final probe = _RouteProbe();
    final stores = await buildHarness(client);
    await tester.pumpWidget(stores.build(
      Scaffold(
        body: _EntryButton(
          onTap: (context) => openDetail(
            context,
            _kId,
            '测试剧名',
            coverHint: 'cover',
            contentType: '漫剧',
            autoplay: true,
          ),
        ),
      ),
      observer: probe,
    ));

    await tester.tap(find.byType(ElevatedButton));
    await tester.pump();
    await tester.pump();

    expect(probe.lastPushed, isNotNull, reason: 'openDetail 必须 push 路由');
    expect(probe.lastPushed!.settings.name, kRouteNameDetail);
    expect(probe.lastPushed!.settings.arguments, isA<LastRoute>());
    final detail = tester.widget<DetailScreen>(find.byType(DetailScreen));
    expect(detail.seriesId, _kId);
    expect(detail.contentType, '漫剧', reason: '继续观看类型必须透传');
    expect(detail.autoplay, isTrue, reason: '继续观看必须自动续播');
    expect(detail.coverHint, 'cover');
  });

  test('_ContinueCard.onTap 收敛到 openDetail 并透传类型/自动续播', () {
    final String source = File('lib/screens/discover_screen.dart')
        .readAsStringSync();
    final int start = source.indexOf('class _ContinueCard');
    expect(start, greaterThan(0));
    final int end = source.indexOf('\n}', start);
    final String body = source.substring(start, end);
    expect(body, contains('openDetail('));
    expect(body, contains('contentType: entry.contentType'));
    expect(body, contains('autoplay: true'));
    expect(body, contains('coverHint: entry.coverUrl'));
    expect(body, isNot(contains('Navigator.of(context).push')),
        reason: '继续观看不再绕过统一入口');
  });

  test('6 处 DetailScreen 构造点统一由组件内守卫兜底', () {
    final detail = File('lib/screens/detail_screen.dart').readAsStringSync();
    final int start = detail.indexOf('Future<void> _reload() async {');
    expect(start, greaterThan(0));
    final String reload = detail.substring(
      start,
      detail.indexOf('\n  }', start),
    );
    expect(reload, contains('isHongguoSeriesId(widget.seriesId)'));

    // discover / openDetail / session_resume / main×2 / random_feed。
    for (final path in [
      'lib/screens/discover_screen.dart',
      'lib/screens/detail_screen.dart',
      'lib/screens/session_resume.dart',
      'lib/main.dart',
      'lib/screens/random_feed_screen.dart',
    ]) {
      expect(
        File(path).readAsStringSync(),
        contains('DetailScreen('),
        reason: '$path 仍是构造点，必须受 _reload 守卫保护',
      );
    }
  });

  testWidgets('openDetail 对历史坏 key 只弹提示，不 push 详情页', (tester) async {
    final probe = _RouteProbe();
    final stores = await buildHarness(_StubClient());
    await tester.pumpWidget(stores.build(
      Scaffold(
        body: _EntryButton(
          onTap: (context) => openDetail(context, 'xifan:abc', '坏条目'),
        ),
      ),
      observer: probe,
    ));

    await tester.tap(find.byType(ElevatedButton));
    await tester.pump();

    expect(probe.lastPushed, isNull);
    expect(find.text('该条目无法打开，可能来自已下线的来源'), findsOneWidget);
    expect(find.byType(DetailScreen), findsNothing);
  });

  testWidgets('DetailScreen 自守卫：非法 id 不拉详情、提示可返回且写日志',
      (tester) async {
    final client = _StubClient();
    final stores = await buildHarness(client);
    await tester.pumpWidget(
      stores.build(DetailScreen(seriesId: 'xifan:abc', title: '坏条目')),
    );
    await tester.pump();
    await tester.pump();

    expect(client.getSeriesCalls, 0, reason: '非法 id 不发 getSeries');
    expect(find.text('该条目无法打开'), findsOneWidget);
    expect(find.byType(BackButton), findsOneWidget);
    expect(
      ErrorLog.instance.entries.any(
        (e) => e.source == '详情' && e.message.contains('xifan:abc'),
      ),
      isTrue,
      reason: '拦截也要留痕',
    );
  });

  testWidgets('详情主失败写 ErrorLog，diagnostic 进日志而不是只落 UI', (tester) async {
    final client = _StubClient(failGetSeries: true);
    final stores = await buildHarness(client);
    await tester.pumpWidget(
      stores.build(DetailScreen(seriesId: _kId, title: '测试剧名')),
    );
    await tester.pump();
    await tester.pump();

    expect(client.getSeriesCalls, 1);
    final entries =
        ErrorLog.instance.entries.where((e) => e.source == '详情').toList();
    expect(entries, isNotEmpty, reason: '失败必须留痕');
    expect(entries.first.message, contains('sdk: validID rejected'));
    expect(entries.first.stack, isNotNull, reason: '主失败带 stack');
  });
}
