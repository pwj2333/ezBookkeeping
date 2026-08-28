import { describe, expect, it } from 'vitest';

import { createEnterpriseContext } from '@/stores/enterprise.ts';
import { ENTERPRISE_NAV_ITEMS, visibleEnterpriseNavigation } from '@/lib/enterprise.ts';
import { calculateExpenseTotal, updateExpenseDetail } from '@/models/enterprise.ts';

describe('enterprise context', () => {
    it('switches enterprise and book without retaining the previous scope', () => {
        const context = createEnterpriseContext();
        context.setEnterprises([
            { id: 'e1', name: 'One', books: [{ id: 'b1', name: 'Book 1' }] },
            { id: 'e2', name: 'Two', books: [{ id: 'b2', name: 'Book 2' }] }
        ]);
        context.selectEnterprise('e1');
        context.selectBook('b1');
        context.selectEnterprise('e2');
        expect(context.currentEnterpriseId.value).toBe('e2');
        expect(context.currentBookId.value).toBe('b2');
        expect(context.scopeKey.value).toBe('e2:b2');
    });

    it('reselects a valid book when refreshed data removes the current book', () => {
        const context = createEnterpriseContext();
        context.setEnterprises([{ id: 'e1', name: 'One', books: [{ id: 'b1', name: 'Book 1' }, { id: 'b2', name: 'Book 2' }] }]);
        context.selectEnterprise('e1');
        context.selectBook('b2');
        context.setEnterprises([{ id: 'e1', name: 'One', books: [{ id: 'b1', name: 'Book 1' }] }]);
        expect(context.currentBookId.value).toBe('b1');
    });

    it('filters navigation and actions using permissions', () => {
        const visible = visibleEnterpriseNavigation(['enterprise:read', 'expense:create']);
        expect(visible.map(item => item.key)).toContain('workbench');
        expect(visible.map(item => item.key)).toContain('expenses');
        expect(visible.map(item => item.key)).not.toContain('approvals');
        expect(ENTERPRISE_NAV_ITEMS.some(item => item.key === 'audit')).toBe(true);
    });

    it('updates detail rows while preserving the aggregate total', () => {
        const details = [
            { description: 'Travel', amount: 100, taxRate: 0.1 },
            { description: 'Meals', amount: 50, taxRate: 0.06 }
        ];
        const updated = updateExpenseDetail(details, 0, { amount: 120 });
        expect(calculateExpenseTotal(updated)).toBeCloseTo(185);
    });
});
