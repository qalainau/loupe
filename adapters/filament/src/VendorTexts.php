<?php

declare(strict_types=1);

namespace Loupe\Filament;

/**
 * Collects the texts that come from Filament's own translations, for Loupe's `looks.vendor_texts`.
 * The cjk-space check ignores a block whose whole text is one of them (`:label` placeholders match any text), because
 * a plugin cannot change "会議室 作成" ("Create :label" in Filament's ja files).
 *
 * Only strings in which a CJK character touches a space are kept (that is all the check can report), and only for the
 * locales the check covers.
 */
class VendorTexts
{
    public const LOCALES = ['ja', 'zh_CN', 'zh_TW'];

    /**
     * @param  array<int, string>  $locales
     * @return array<string, array<int, string>> locale => strings
     */
    public static function collect(string $vendorDir, array $locales): array
    {
        $out = [];
        $filePond = self::filePondLabels($vendorDir . '/filament/forms/dist/components/file-upload.js');

        foreach (array_values(array_intersect($locales, self::LOCALES)) as $locale) {
            $strings = $filePond[$locale] ?? [];
            $pattern = $vendorDir . '/filament/*/resources/lang/' . $locale . '/{,*/,*/*/}*.php';
            foreach (glob($pattern, GLOB_BRACE) ?: [] as $file) {
                $lang = (static function (string $file) {
                    return include $file;
                })($file);
                if (is_array($lang)) {
                    array_walk_recursive($lang, static function ($value) use (&$strings): void {
                        if (is_string($value)) {
                            $strings[] = $value;
                        }
                    });
                }
            }
            $strings = self::relevant($strings);
            if ($strings !== []) {
                $out[$locale] = $strings;
            }
        }

        return $out;
    }

    /**
     * Strings in which a CJK character touches a space, tags and repeated whitespace normalised, without duplicates.
     *
     * @param  array<int, string>  $strings
     * @return array<int, string>
     */
    public static function relevant(array $strings): array
    {
        $keep = [];
        foreach ($strings as $string) {
            $text = trim((string) preg_replace('/\s+/u', ' ', (string) preg_replace('/<[^>]*>/', ' ', $string)));
            if (preg_match('/[\p{Han}\p{Hiragana}\p{Katakana}\x{3000}-\x{303F}\x{FF00}-\x{FFEF}] | [\p{Han}\p{Hiragana}\p{Katakana}]/u', $text) === 1) {
                $keep[$text] = true;
            }
        }
        $list = array_map('strval', array_keys($keep));
        sort($list);

        return $list;
    }

    /**
     * FilePond's idle labels ("拖放文件，或者 浏览") are not in Filament's PHP lang files: they are the `labelIdle` of the
     * FilePond locale objects bundled in Filament's file-upload.js. Reads `var X={labelIdle:'…'` and the `locale:X` map.
     *
     * @return array<string, array<int, string>> locale => labels
     */
    public static function filePondLabels(string $jsFile): array
    {
        $js = is_file($jsFile) ? (string) file_get_contents($jsFile) : '';
        if ($js === '') {
            return [];
        }
        $labels = [];
        if (preg_match_all('/(?:var\s+|,)([\w$]+)=\{labelIdle:(?:\'((?:[^\'\\\\]|\\\\.)*)\'|"((?:[^"\\\\]|\\\\.)*)")/', $js, $m, PREG_SET_ORDER)) {
            foreach ($m as $hit) {
                $labels[$hit[1]] = self::unescapeJs(($hit[2] ?? '') !== '' ? $hit[2] : ($hit[3] ?? ''));
            }
        }
        $out = [];
        foreach (self::LOCALES as $locale) {
            if (preg_match('/[,{]' . preg_quote($locale, '/') . ':([\w$]+)[,}]/', $js, $hit) === 1 && isset($labels[$hit[1]])) {
                $out[$locale] = [$labels[$hit[1]]];
            }
        }

        return $out;
    }

    protected static function unescapeJs(string $literal): string
    {
        $text = (string) preg_replace_callback('/\\\\u([0-9A-Fa-f]{4})|\\\\x([0-9A-Fa-f]{2})/', static function (array $m): string {
            $code = hexdec($m[1] !== '' ? $m[1] : $m[2]);

            return mb_chr((int) $code, 'UTF-8');
        }, $literal);

        return stripcslashes($text);
    }
}
