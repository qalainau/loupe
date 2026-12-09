<?php

declare(strict_types=1);

namespace Loupe\Laravel;

use Illuminate\Foundation\Http\FormRequest;
use ReflectionMethod;
use ReflectionNamedType;
use Throwable;

final class FormRequestRules
{
    /** Read a resource controller's literal store/update rules without dispatching a request. */
    public static function forAction(string $action): array
    {
        [$controller, $method] = array_pad(explode('@', $action, 2), 2, null);
        $target = ['create' => 'store', 'edit' => 'update'][$method] ?? null;
        if ($target === null || ! method_exists($controller, $target)) {
            return [];
        }
        try {
            foreach ((new ReflectionMethod($controller, $target))->getParameters() as $parameter) {
                $type = $parameter->getType();
                if (! $type instanceof ReflectionNamedType || ! is_subclass_of($type->getName(), FormRequest::class)) {
                    continue;
                }
                $method = new ReflectionMethod($type->getName(), 'rules');
                return self::normalize(self::readLiteralRules($method));
            }
        } catch (Throwable) {
            // Dynamic rules or a controller unavailable in this environment use rendered-form discovery.
        }
        return [];
    }

    /** Parse string and string-list declarations. Never run application rule builders. */
    private static function readLiteralRules(ReflectionMethod $method): array
    {
        $file = $method->getFileName();
        if (! is_string($file) || ! is_readable($file)) {
            return [];
        }
        $lines = file($file);
        $source = implode('', array_slice($lines, $method->getStartLine() - 1, $method->getEndLine() - $method->getStartLine() + 1));
        $tokens = array_values(array_filter(token_get_all('<?php ' . $source), static fn ($t) =>
            ! is_array($t) || ! in_array($t[0], [T_WHITESPACE, T_COMMENT, T_DOC_COMMENT], true)));
        $methods = array_keys(array_filter($tokens, static fn ($t, $i) =>
            is_array($t) && $t[0] === T_FUNCTION && ($tokens[$i + 1][1] ?? null) === 'rules', ARRAY_FILTER_USE_BOTH));
        if (count($methods) !== 1) {
            return [];
        }
        $i = $methods[0];
        while (isset($tokens[$i]) && $tokens[$i] !== '{') {
            $i++;
        }
        if (($tokens[++$i][0] ?? null) !== T_RETURN || ($tokens[++$i] ?? null) !== '[') {
            return [];
        }
        $i++;
        $fields = [];
        while (($tokens[$i] ?? null) !== ']') {
            $name = self::readString($tokens, $i);
            if ($name === null || ($tokens[$i++][0] ?? null) !== T_DOUBLE_ARROW) {
                return [];
            }
            if (($tokens[$i] ?? null) === '[') {
                $i++;
                $rules = [];
                while (($tokens[$i] ?? null) !== ']') {
                    $rule = self::readString($tokens, $i);
                    if ($rule === null) {
                        return [];
                    }
                    $rules[] = $rule;
                    if (($tokens[$i] ?? null) !== ',') {
                        break;
                    }
                    $i++;
                }
                if (($tokens[$i++] ?? null) !== ']') {
                    return [];
                }
                $fields[$name] = $rules;
            } else {
                $rule = self::readString($tokens, $i);
                if ($rule === null) {
                    return [];
                }
                $fields[$name] = $rule;
            }
            if (($tokens[$i] ?? null) !== ',') {
                break;
            }
            $i++;
        }
        return ($tokens[$i++] ?? null) === ']' && ($tokens[$i++] ?? null) === ';' && ($tokens[$i] ?? null) === '}' ? $fields : [];
    }

    private static function readString(array $tokens, int &$index): ?string
    {
        $token = $tokens[$index++] ?? null;
        if (! is_array($token) || $token[0] !== T_CONSTANT_ENCAPSED_STRING || str_contains($token[1], '\\')) {
            return null;
        }
        return substr($token[1], 1, -1);
    }

    private static function normalize(array $fields): array
    {
        $result = [];
        foreach ($fields as $name => $definition) {
            $rules = [];
            foreach ((array) $definition as $value) {
                if (is_string($value) && ! str_contains($value, 'regex:')) {
                    array_push($rules, ...explode('|', $value));
                }
            }
            $numeric = in_array('numeric', $rules, true) || in_array('integer', $rules, true);
            foreach ($rules as $rule) {
                if (in_array($rule, ['required', 'email', 'numeric', 'integer'], true)) {
                    $result[$name][] = $rule;
                } elseif (preg_match('/^(min|max):(-?\d+(?:\.\d+)?)$/D', $rule, $parts)) {
                    if ($numeric || in_array('string', $rules, true) || in_array('email', $rules, true)) {
                        $result[$name][] = $parts[1] . ($numeric ? '' : 'length') . ':' . $parts[2];
                    }
                }
            }
        }
        return $result;
    }
}
