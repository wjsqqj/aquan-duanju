import 'package:aquan_duanju/core/series_id.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  group('isHongguoSeriesId（对齐 Go sdk.validID：4–25 位纯数字）', () {
    test('合法长度：4 / 16 / 25 位纯数字', () {
      expect(isHongguoSeriesId('1234'), isTrue);
      expect(isHongguoSeriesId('7709153171259542'), isTrue);
      expect(isHongguoSeriesId('1234567890123456789012345'), isTrue);
    });

    test('过短 / 过长 / 空串都不合法', () {
      expect(isHongguoSeriesId(''), isFalse);
      expect(isHongguoSeriesId('123'), isFalse);
      expect(isHongguoSeriesId('12345678901234567890123456'), isFalse);
    });

    test('非数字：字母、冒号、空格、连字符一律拒绝', () {
      for (final id in [
        'xifan:12345',
        'sourceKey:itemId',
        '1234a',
        ' 1234',
        '1234 ',
        '1234-5',
        '１２３４',
      ]) {
        expect(isHongguoSeriesId(id), isFalse, reason: '$id 不应进红果详情');
      }
    });
  });
}
