// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

// KEEP IN SYNC with server/app/template_engine.go (same token syntax, system tokens, and per-type formatting rules).

import {DateTime} from 'luxon';
import {GlobalState} from '@mattermost/types/store';
import {getCurrentUser} from 'mattermost-redux/selectors/entities/users';

import {PropertyField, PropertyFieldType} from 'src/types/properties';

// System token names recognized by the template engine (case-insensitive).
export const SYSTEM_TOKENS = new Set(['SEQ', 'OWNER', 'CREATOR', 'RUN_DATE']);

// System tokens that a property field with the same name overrides, so templates written against
// such a field before the token existed keep their meaning. Every other token wins over a field.
// KEEP IN SYNC with fieldOverridableTokens in server/app/template_engine.go.
export const FIELD_OVERRIDABLE_TOKENS = new Set(['RUN_DATE']);

const DEFAULT_OWNER_TOKEN = "Owner's name";
const DEFAULT_CREATOR_TOKEN = "Creator's name";

// Minimum millisecond epoch value used to distinguish epoch-ms timestamps from
// compact YYYYMMDD integers (e.g. 20250101). Values below this threshold are
// treated as non-epoch integers. 1e12 ms ≈ Sep 9, 2001.
const EPOCH_MS_MIN = 1_000_000_000_000;

/**
 * Mirrors server/app.FormatSequentialID.
 * Returns empty string for runNumber === 0 (standalone / pre-feature runs).
 */
export function formatSequentialID(prefix: string, runNumber: number): string {
    if (runNumber === 0) {
        return '';
    }
    const padded = String(runNumber).padStart(5, '0');
    return prefix ? `${prefix}-${padded}` : padded;
}

/**
 * Mirrors the server's {RUN_DATE} formatting: YYYY-MM-DD in the given IANA timezone,
 * falling back to UTC when the timezone is empty or unknown.
 */
export function formatRunDate(epochMs: number, timeZone?: string): string {
    let date = DateTime.fromMillis(epochMs, {zone: timeZone || 'UTC'});
    if (!date.isValid) {
        date = DateTime.fromMillis(epochMs, {zone: 'UTC'});
    }
    return date.toISODate() ?? '';
}

type UserTimezoneSettings = {
    useAutomaticTimezone?: string | boolean;
    automaticTimezone?: string;
    manualTimezone?: string;
};

/**
 * The IANA timezone the server uses for {RUN_DATE}, mirroring timeutils.GetUserTimezone: the
 * automatic timezone unless useAutomaticTimezone is exactly "false". This intentionally differs
 * from mattermost-redux's getUserCurrentTimezone when the key is missing or empty.
 */
export function runDateTimezone(timezone?: UserTimezoneSettings | null): string {
    if (!timezone) {
        return '';
    }
    const useManual = String(timezone.useAutomaticTimezone) === 'false';
    return (useManual ? timezone.manualTimezone : timezone.automaticTimezone) ?? '';
}

// The current user's timezone as the server resolves it for {RUN_DATE}.
export const getCurrentUserRunDateTimezone = (state: GlobalState) => runDateTimezone(getCurrentUser(state)?.timezone);

// Names of field-overridable system tokens hidden by a property field with the same name (upper-cased).
export function shadowedSystemTokens(fieldNames: string[]): string[] {
    return fieldNames.map((n) => n.trim().toUpperCase()).filter((n) => FIELD_OVERRIDABLE_TOKENS.has(n));
}

// Extract field names referenced in a template. System tokens are excluded unless they are
// field-overridable and one of fieldNames has the same name, since that field then wins.
export function extractTemplateFieldNames(template: string, fieldNames: string[] = []): string[] {
    const shadowed = new Set(shadowedSystemTokens(fieldNames));
    const names: string[] = [];
    const re = /\{([^}]+)\}/g;
    let match;
    while ((match = re.exec(template)) !== null) {
        const name = match[1].trim();
        const upper = name.toUpperCase();
        if (!SYSTEM_TOKENS.has(upper) || shadowed.has(upper)) {
            names.push(name);
        }
    }
    return names;
}

// Whether the template references a system token that a property field could override.
export function referencesFieldOverridableToken(template: string): boolean {
    return [...template.matchAll(/\{([^}]+)\}/g)].some((m) => FIELD_OVERRIDABLE_TOKENS.has(m[1].trim().toUpperCase()));
}

// Walk {…} groups. A name that itself contains '{' swallowed a later token, as in /{a{SEQ}.
// Step one character and keep scanning, the way the server resumes at the next rune.
// Other names are visited whole so an unknown field is still hinted.
function forEachTemplateBrace(template: string, visit: (name: string, index: number) => void): void {
    let i = 0;
    while (i < template.length) {
        if (template[i] !== '{') {
            i += 1;
            continue;
        }
        const match = (/^\{([^}]+)\}/).exec(template.slice(i));
        const name = match ? match[1].trim() : '';
        if (!match || !name || name.includes('{')) {
            i += 1;
            continue;
        }
        visit(name, i);
        i += match[0].length;
    }
}

// Field names in a template that are neither system tokens nor known fields.
// skipJsonLike drops names containing " or :, so JSON such as {"a": 1} is not hinted.
export function unknownTemplateFieldNames(template: string, fieldNames: string[], options?: {skipJsonLike?: boolean}): string[] {
    const known = new Set(fieldNames.map((name) => name.toUpperCase()));
    const names: string[] = [];
    forEachTemplateBrace(template, (name) => {
        if (SYSTEM_TOKENS.has(name.toUpperCase()) || known.has(name.toUpperCase())) {
            return;
        }
        if (options?.skipJsonLike && (name.includes('"') || name.includes(':'))) {
            return;
        }
        names.push(name);
    });
    return names;
}

// A known {Name} whose start is still inside the command trigger, including one that straddles it.
export function slashCommandTriggerVariable(command: string, fieldNames: string[]): string | null {
    const known = new Set<string>([...SYSTEM_TOKENS].map((name) => name.toUpperCase()));
    fieldNames.forEach((name) => known.add(name.trim().toUpperCase()));
    const trimmed = command.trim();
    const spaceAt = trimmed.search(/\s/);
    const triggerEnd = spaceAt === -1 ? trimmed.length : spaceAt;
    let found: string | null = null;
    forEachTemplateBrace(trimmed, (name, index) => {
        if (found === null && known.has(name.toUpperCase()) && index < triggerEnd) {
            found = name;
        }
    });
    return found;
}

// Case-insensitive {Old Name} → {New Name}, matching the server's ReplaceFieldInTemplate.
export function replaceFieldInTemplate(template: string, oldName: string, newName: string): string {
    if (!template || !oldName) {
        return template;
    }
    const escaped = oldName.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

    // u folds case the way the server does, and [\s\p{Z}] is the server's padding.
    // A function replacement keeps $& and $$ in the new name as literal text.
    return template.replace(new RegExp(`\\{[\\s\\p{Z}]*${escaped}[\\s\\p{Z}]*\\}`, 'giu'), () => `{${newName}}`);
}

export type BuildTemplatePreviewOptions = {
    prefix?: string;
    userMap?: Record<string, string>;
    ownerUserId?: string;
    creatorUserId?: string;
    nextRunNumber?: number;
    ownerFallback?: string;
    creatorFallback?: string;

    // IANA timezone of the run creator, used for {RUN_DATE}; defaults to UTC like the server.
    creatorTimezone?: string;
};

// Build a template preview with standard system token substitution.
// SEQ renders as "<prefix>-<N>" when both are set, otherwise falls back to
// "<prefix>-N" or just "N".
// OWNER and CREATOR resolve to the display name from userMap when ownerUserId/creatorUserId are
// provided; otherwise they fall back to ownerFallback / creatorFallback (callers should pass
// a localized string from formatMessage; defaults to English for non-React contexts).
// RUN_DATE resolves to today's date in creatorTimezone.
export function buildTemplatePreview(
    template: string,
    fields: PropertyField[],
    values: Record<string, unknown>,
    options: BuildTemplatePreviewOptions = {},
): string {
    const {prefix, userMap, ownerUserId, creatorUserId, nextRunNumber, ownerFallback, creatorFallback, creatorTimezone} = options;
    const ownerName = (ownerUserId && userMap?.[ownerUserId]) || ownerFallback || DEFAULT_OWNER_TOKEN;
    const creatorName = (creatorUserId && userMap?.[creatorUserId]) || creatorFallback || DEFAULT_CREATOR_TOKEN;
    let seqValue: string;
    if (nextRunNumber == null || nextRunNumber === 0) {
        seqValue = prefix ? `${prefix}-N` : 'N';
    } else {
        seqValue = formatSequentialID(prefix ?? '', nextRunNumber);
    }
    return resolveTemplatePreview(template, fields, values, {
        SEQ: seqValue,
        OWNER: ownerName,
        CREATOR: creatorName,
        RUN_DATE: formatRunDate(Date.now(), creatorTimezone),
    }, userMap);
}

// Resolve a template string client-side for preview purposes.
// System tokens: {SEQ} → "N", {OWNER} → ownerFallback, {CREATOR} → creatorFallback,
// {RUN_DATE} → today's date (UTC).
// Custom systemTokens parameter allows callers to provide display values (takes precedence).
// System tokens win over a field with the same name, except FIELD_OVERRIDABLE_TOKENS, matching the server.
// ownerFallback / creatorFallback should be a localized string from formatMessage when called
// from React; defaults to English for non-React contexts.
// userMap maps user IDs to display names for resolving user/multiuser field values.
export function resolveTemplatePreview(
    template: string,
    fields: PropertyField[],
    values: Record<string, unknown>,
    systemTokens?: Record<string, string>,
    userMap?: Record<string, string>,
): string {
    const normalizedSystemTokens: Record<string, string> = {};
    if (systemTokens) {
        for (const [k, v] of Object.entries(systemTokens)) {
            normalizedSystemTokens[k.toUpperCase()] = v;
        }
    }
    const defaultSystemTokens: Record<string, string> = {
        SEQ: 'N',
        OWNER: DEFAULT_OWNER_TOKEN,
        CREATOR: DEFAULT_CREATOR_TOKEN,
        ...normalizedSystemTokens,
    };
    if (!('RUN_DATE' in defaultSystemTokens)) {
        defaultSystemTokens.RUN_DATE = formatRunDate(Date.now());
    }

    const fieldByName = new Map(fields.map((f) => [f.name.trim().toLowerCase(), f]));

    return template.replace(/\{([^}]+)\}/g, (match, inner: string) => {
        const name = inner.trim();
        const upper = name.toUpperCase();

        const field = fieldByName.get(name.toLowerCase());
        if (upper in defaultSystemTokens && !(field && FIELD_OVERRIDABLE_TOKENS.has(upper))) {
            return defaultSystemTokens[upper];
        }
        if (!field) {
            return match;
        }
        const val = values[field.id];
        if (val === undefined || val === null || val === '') {
            return match;
        }
        if (field.type === PropertyFieldType.Select && typeof val === 'string' && field.attrs?.options) {
            const opt = field.attrs?.options.find((o) => o.id === val);
            return opt?.name ?? val;
        }
        if (field.type === PropertyFieldType.Multiselect && Array.isArray(val) && field.attrs?.options) {
            return val.map((v: string) => {
                const opt = field.attrs?.options?.find((o) => o.id === v);
                return opt?.name ?? v;
            }).join(', ');
        }
        if (field.type === PropertyFieldType.User && typeof val === 'string' && val) {
            return userMap?.[val] ?? val;
        }
        if (field.type === PropertyFieldType.Multiuser && Array.isArray(val)) {
            return val.map((v: string) => userMap?.[v] ?? v).join(', ');
        }
        if (field.type === PropertyFieldType.Date && typeof val === 'string' && val) {
            const epoch = parseInt(val, 10);

            // Require > 1e12 to distinguish epoch-ms values from compact YYYYMMDD
            // integers (e.g. parseInt('20250101') === 20250101 which is > 0 but
            // represents 1970-01-01 as a timestamp, not 2025-01-01).
            if (!isNaN(epoch) && epoch >= EPOCH_MS_MIN) {
                return new Date(epoch).toISOString().split('T')[0];
            }

            // Treat bare YYYY-MM-DD strings as UTC to avoid timezone-offset date shifts.
            const isoDate = (/^\d{4}-\d{2}-\d{2}$/).test(val) ? val + 'T00:00:00Z' : val;
            const d = new Date(isoDate);
            if (!isNaN(d.getTime())) {
                // Extract the date portion directly from the original string to avoid UTC conversion shifting the date
                const dateMatch = val.match(/^(\d{4}-\d{2}-\d{2})/);
                return dateMatch ? dateMatch[1] : d.toISOString().split('T')[0];
            }
            return val; // unknown format — return raw value as-is
        }
        if (field.type === PropertyFieldType.Date && typeof val === 'number') {
            if (val >= EPOCH_MS_MIN) {
                return new Date(val).toISOString().split('T')[0];
            }
            return String(val);
        }
        return String(val);
    });
}
