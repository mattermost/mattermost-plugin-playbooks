// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

// KEEP IN SYNC with server/app/template_engine.go (same token syntax, system tokens, and per-type formatting rules).

import {PropertyField, PropertyFieldType} from 'src/types/properties';

// System token names recognized by the template engine (case-insensitive).
// A property field with the same name takes precedence over the token.
export const SYSTEM_TOKENS = new Set(['SEQ', 'OWNER', 'CREATOR', 'RUN_DATE']);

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
    const format = (tz: string) => {
        const parts = new Intl.DateTimeFormat('en-US', {timeZone: tz, year: 'numeric', month: '2-digit', day: '2-digit'}).formatToParts(new Date(epochMs));
        const part = (type: Intl.DateTimeFormatPartTypes) => parts.find((p) => p.type === type)?.value ?? '';
        return `${part('year')}-${part('month')}-${part('day')}`;
    };
    try {
        return format(timeZone || 'UTC');
    } catch {
        return format('UTC');
    }
}

// Names of system tokens hidden by a property field with the same name (upper-cased).
export function shadowedSystemTokens(fieldNames: string[]): string[] {
    return fieldNames.map((n) => n.trim().toUpperCase()).filter((n) => SYSTEM_TOKENS.has(n));
}

// Extract field names referenced in a template. System tokens are excluded unless one of
// fieldNames has the same name, since such a field takes precedence over the token.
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

// Whether the template references a system token that a property field could shadow.
export function referencesSystemToken(template: string): boolean {
    return [...template.matchAll(/\{([^}]+)\}/g)].some((m) => SYSTEM_TOKENS.has(m[1].trim().toUpperCase()));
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
// A field with the same name as a system token takes precedence over the token, matching the server.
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
        RUN_DATE: formatRunDate(Date.now()),
        ...normalizedSystemTokens,
    };

    const fieldByName = new Map(fields.map((f) => [f.name.toLowerCase(), f]));

    return template.replace(/\{([^}]+)\}/g, (match, inner: string) => {
        const name = inner.trim();
        const upper = name.toUpperCase();

        const field = fieldByName.get(name.toLowerCase());
        if (!field) {
            return upper in defaultSystemTokens ? defaultSystemTokens[upper] : match;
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
