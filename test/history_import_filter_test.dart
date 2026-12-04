import 'dart:convert';
import 'dart:io';

import 'package:aquan_duanju/store/stores.dart';
import 'package:flutter_test/flutter_test.dart';

Map<String, dynamic> _entry(String id, {String sourceKey = ''}) => HistoryEntry(
      seriesId: id,
      title: id,
      episode: 1,
      episodes: 10,
      position: 30,
      sourceKey: sourceKey,
    ).toJson();

void main() {
  late Directory dir;
  late File file;

  setUp(() {
    dir = Directory.systemTemp.createTempSync('aquan_history_import_filter');
    file = File('${dir.path}${Platform.pathSeparator}aquan_history.json');
    addTearDown(() {
      if (dir.existsSync()) dir.deleteSync(recursive: true);
    });
  });

  test('importData 丢弃坏 key 并回写，保留合法红果与第三方源记录', () async {
    final store = HistoryStore(testDirectory: dir);
    await store.ensureLoaded();

    final merged = await store.importData({
      'xifan:duanju:123': _entry('xifan:duanju:123'),
      'cms:item-9': _entry('cms:item-9'),
      '1234567890': _entry('1234567890'),
      // 第三方源正常写入的形态：带 source_key，不能当坏 key 丢。
      'cms:item-10': _entry('cms:item-10', sourceKey: 'cms'),
      // 普通非数字旧 key（无冒号）沿用既有兼容口径，仍可导入。
      'old1': _entry('old1'),
    });

    expect(merged, 3);
    expect(store.get('xifan:duanju:123'), isNull);
    expect(store.get('cms:item-9'), isNull);
    expect(store.get('1234567890'), isNotNull);
    expect(store.get('cms:item-10'), isNotNull);
    expect(store.get('old1'), isNotNull);

    final onDisk = jsonDecode(file.readAsStringSync()) as Map<String, dynamic>;
    expect(onDisk.containsKey('xifan:duanju:123'), isFalse);
    expect(onDisk.containsKey('cms:item-9'), isFalse);
    expect(onDisk.containsKey('1234567890'), isTrue);
  });

  test('loadFromDisk 用同一判定过滤并回写', () async {
    file.writeAsStringSync(jsonEncode({
      'xifan:duanju:123': _entry('xifan:duanju:123'),
      'cms:item-9': _entry('cms:item-9'),
      'cms:item-10': _entry('cms:item-10', sourceKey: 'cms'),
      '1234567890': _entry('1234567890'),
    }));

    final store = HistoryStore(testDirectory: dir);
    await store.loadFromDisk();

    expect(store.get('xifan:duanju:123'), isNull);
    expect(store.get('cms:item-9'), isNull);
    expect(store.get('cms:item-10'), isNotNull);
    expect(store.get('1234567890'), isNotNull);

    final onDisk = jsonDecode(file.readAsStringSync()) as Map<String, dynamic>;
    expect(onDisk.keys, isNot(contains('xifan:duanju:123')));
    expect(onDisk.keys, isNot(contains('cms:item-9')));
    expect(onDisk.keys, contains('cms:item-10'));
  });
}
