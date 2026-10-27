import { describe, expect, it } from 'vitest';
import { extension, filterQuery, formatBytes } from './lib';
import type { Filters } from './types';

const filters: Filters = { section: 'all', query: '', kind: '', tag: '', fields: {}, collection: '', sort: 'newest', after: '', before: '' };

describe('library query and formatting', () => {
  it('combines filters without losing non-ASCII tags or literal query characters', () => {
    const query = new URLSearchParams(filterQuery({ ...filters, section: 'favorites', query: 'cover & art', tag: '\u5c01\u9762', kind: 'image' }, 60));
    expect(query.get('q')).toBe('cover & art');
    expect(query.get('tag')).toBe('\u5c01\u9762');
    expect(query.get('favorite')).toBe('true');
    expect(query.get('offset')).toBe('60');
  });
  it('makes the final date inclusive using an exclusive next-day bound', () => {
    const query = new URLSearchParams(filterQuery({ ...filters, after: '2026-02-01', before: '2026-02-28' }));
    expect(query.get('after')).toBe('2026-02-01T00:00:00.000Z');
    expect(query.get('before')).toBe('2026-03-01T00:00:00.000Z');
  });
  it('encodes multiple custom-field filters independently and deterministically', () => {
    const query = new URLSearchParams(filterQuery({
      ...filters,
      fields: { author: 'A&B', license: "Studio's choice" },
    }));
    expect(query.get('field.author')).toBe('A&B');
    expect(query.get('field.license')).toBe("Studio's choice");
    expect(filterQuery({ ...filters, fields: { z: 'last', a: 'first' } }))
      .toBe(filterQuery({ ...filters, fields: { a: 'first', z: 'last' } }));
  });
  it('formats file metadata', () => {
    expect(formatBytes(0)).toBe('0 B');
    expect(formatBytes(1536)).toBe('1.5 KB');
    expect(formatBytes(1024 ** 3)).toBe('1 GB');
    expect(extension('cover.final.psd')).toBe('PSD');
    expect(extension('LICENSE')).toBe('FILE');
  });
});