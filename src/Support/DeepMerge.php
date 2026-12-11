<?php

namespace Tether\Support;

/** Generic deep merge - lives in Support/ because nothing about it is channel-specific. */
final class DeepMerge
{
    /**
     * Recursively merge $override into $base. Scalars and lists in $override
     * replace; nested associative arrays merge key-by-key so unrelated existing
     * keys survive (e.g. agents.coder update never clobbers agents.supervisor).
     */
    public static function merge(array $base, array $override): array
    {
        foreach ($override as $key => $value) {
            if (is_array($value) && isset($base[$key]) && is_array($base[$key])
                && ! array_is_list($value) && ! array_is_list($base[$key])) {
                $base[$key] = self::merge($base[$key], $value);
            } else {
                $base[$key] = $value;
            }
        }

        return $base;
    }
}
