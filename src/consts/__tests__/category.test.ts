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

    it('provides enterprise expense, income, and fund-transfer categories', () => {
        expect(DEFAULT_EXPENSE_CATEGORIES.map(category => category.name)).toEqual([
            '营业成本', '人力成本', '办公与场地', '差旅交通', '行政与通信',
            '市场与销售', '专业服务', '税费与财务', '其他支出'
        ]);
        expect(DEFAULT_INCOME_CATEGORIES.map(category => category.name)).toEqual([
            '主营业务收入', '其他业务收入', '其他收入'
        ]);
        expect(DEFAULT_TRANSFER_CATEGORIES.map(category => category.name)).toEqual([
            '资金调拨', '借款与往来'
        ]);
        expect(DEFAULT_EXPENSE_CATEGORIES.flatMap(category => category.subCategories)
            .some(category => category.name === '食品')).toBe(false);
    });

    it('displays enterprise category names without untranslated lookup keys', async () => {
        const categories = await getLocalizedDefaultCategories('zh_Hans');
        const englishCategories = await getLocalizedDefaultCategories('en');
        const expenseCategory = categories[CategoryType.Expense]![0]!;
        const incomeCategory = categories[CategoryType.Income]![0]!;
        const transferCategory = categories[CategoryType.Transfer]![0]!;

        expect(expenseCategory.name).toBe('营业成本');
        expect(expenseCategory.subCategories[0]!.name).toBe('采购成本');
        expect(incomeCategory.name).toBe('主营业务收入');
        expect(transferCategory.name).toBe('资金调拨');
        expect(englishCategories[CategoryType.Expense]![0]!.name).toBe('营业成本');
    }, 30000);
});
