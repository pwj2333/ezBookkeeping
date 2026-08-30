import { beforeAll, describe, expect, it, vi } from 'vitest';
import { createSSRApp } from 'vue';
import { createPinia } from 'pinia';
import { createI18n } from 'vue-i18n';
import { renderToString } from 'vue/server-renderer';

import {
    DEFAULT_EXPENSE_CATEGORIES,
    DEFAULT_INCOME_CATEGORIES,
    DEFAULT_TRANSFER_CATEGORIES
} from '@/consts/category.ts';
import { CategoryType, type LocalizedPresetCategory } from '@/core/category.ts';

async function getLocalizedDefaultCategories(locale: string): Promise<Record<string, LocalizedPresetCategory[]>> {
    const { getI18nOptions, useI18n } = await import('@/locales/helpers.ts');
    let categories: Record<string, LocalizedPresetCategory[]> | undefined;
    const app = createSSRApp({
        setup() {
            categories = useI18n().getAllTransactionDefaultCategories(0, locale);
            return () => null;
        }
    });

    app.use(createPinia());
    app.use(createI18n(getI18nOptions()));
    await renderToString(app);

    return categories!;
}

describe('enterprise default categories', () => {
    beforeAll(() => {
        vi.stubGlobal('window', { location: { pathname: '/' } });
        vi.stubGlobal('localStorage', {
            getItem: () => null,
            removeItem: () => undefined,
            setItem: () => undefined
        });
    });

    it('uses enterprise subjects instead of lifestyle categories', () => {
        expect(DEFAULT_EXPENSE_CATEGORIES.map(category => category.name)).toEqual([
            '\u8425\u4e1a\u6210\u672c', '\u4eba\u529b\u6210\u672c', '\u529e\u516c\u4e0e\u573a\u5730', '\u5dee\u65c5\u4ea4\u901a', '\u884c\u653f\u4e0e\u901a\u4fe1',
            '\u5e02\u573a\u4e0e\u9500\u552e', '\u4e13\u4e1a\u670d\u52a1', '\u7a0e\u8d39\u4e0e\u8d22\u52a1', '\u5176\u4ed6\u652f\u51fa'
        ]);
        expect(DEFAULT_INCOME_CATEGORIES.map(category => category.name)).toEqual([
            '\u4e3b\u8425\u4e1a\u52a1\u6536\u5165', '\u5176\u4ed6\u4e1a\u52a1\u6536\u5165', '\u5176\u4ed6\u6536\u5165'
        ]);
        expect(DEFAULT_TRANSFER_CATEGORIES.map(category => category.name)).toEqual([
            '\u8d44\u91d1\u8c03\u62e8', '\u501f\u6b3e\u4e0e\u5f80\u6765'
        ]);
        expect(DEFAULT_EXPENSE_CATEGORIES.flatMap(category => category.subCategories)
            .map(category => category.name)).not.toContain('\u98df\u54c1');
    });

    it('keeps enterprise names when a locale has no preset translation', async () => {
        const categories = await getLocalizedDefaultCategories('en');

        expect(categories[CategoryType.Expense]![0]!.name).toBe('\u8425\u4e1a\u6210\u672c');
        expect(categories[CategoryType.Expense]![0]!.subCategories[0]!.name).toBe('\u91c7\u8d2d\u6210\u672c');
        expect(categories[CategoryType.Income]![0]!.name).toBe('\u4e3b\u8425\u4e1a\u52a1\u6536\u5165');
        expect(categories[CategoryType.Transfer]![0]!.name).toBe('\u8d44\u91d1\u8c03\u62e8');
    });
});
