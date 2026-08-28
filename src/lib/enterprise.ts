export interface EnterpriseNavigationItem {
    key: string;
    label: string;
    path: string;
    permission: string;
}

export const ENTERPRISE_NAV_ITEMS: EnterpriseNavigationItem[] = [
    { key: 'workbench', label: 'Workbench', path: '/enterprise/workbench', permission: 'enterprise:read' },
    { key: 'expenses', label: 'Expenses', path: '/enterprise/expenses', permission: 'expense:read' },
    { key: 'approvals', label: 'Approvals', path: '/enterprise/approvals', permission: 'expense:approve' },
    { key: 'vouchers', label: 'Vouchers', path: '/enterprise/vouchers', permission: 'voucher:read' },
    { key: 'reports', label: 'Reports', path: '/enterprise/reports', permission: 'enterprise:read' },
    { key: 'management', label: 'Enterprise Management', path: '/enterprise/management', permission: 'member:manage' },
    { key: 'audit', label: 'Audit Log', path: '/enterprise/audit', permission: 'enterprise:read' }
];

export function visibleEnterpriseNavigation(permissions: string[]): EnterpriseNavigationItem[] {
    const granted = new Set(permissions.map(permission => permission.toLowerCase()));
    const can = (permission: string): boolean => granted.has(permission) ||
        (permission === 'expense:read' && (granted.has('expense:create') || granted.has('expense:update') || granted.has('expense:approve'))) ||
        (permission === 'voucher:read' && (granted.has('voucher:create') || granted.has('voucher:post')));
    return ENTERPRISE_NAV_ITEMS.filter(item => can(item.permission));
}
