export interface EnterpriseBook {
    id: string;
    name: string;
    currency?: string;
}

export interface EnterpriseInfo {
    id: string;
    name: string;
    books: EnterpriseBook[];
    permissions?: string[];
}

export interface ExpenseDetail {
    description: string;
    amount: number;
    taxRate: number;
    attachment?: string;
}

export function updateExpenseDetail(details: ExpenseDetail[], index: number, patch: Partial<ExpenseDetail>): ExpenseDetail[] {
    if (index < 0 || index >= details.length) return details.slice();
    return details.map((detail, detailIndex) => detailIndex === index ? { ...detail, ...patch } : { ...detail });
}

export function calculateExpenseTotal(details: ExpenseDetail[]): number {
    return details.reduce((total, detail) => total + detail.amount * (1 + detail.taxRate), 0);
}
