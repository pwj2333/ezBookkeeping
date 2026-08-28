import { computed, ref } from 'vue';
import { defineStore } from 'pinia';

import type { EnterpriseBook, EnterpriseInfo } from '@/models/enterprise.ts';

export function createEnterpriseContext() {
    const enterprises = ref<EnterpriseInfo[]>([]);
    const currentEnterpriseId = ref<string | null>(null);
    const currentBookId = ref<string | null>(null);
    const permissions = ref<string[]>([]);

    const currentEnterprise = computed(() => enterprises.value.find(item => item.id === currentEnterpriseId.value) ?? null);
    const books = computed<EnterpriseBook[]>(() => currentEnterprise.value?.books ?? []);
    const currentBook = computed(() => books.value.find(item => item.id === currentBookId.value) ?? null);
    const scopeKey = computed(() => currentEnterpriseId.value && currentBookId.value ? `${currentEnterpriseId.value}:${currentBookId.value}` : null);

    function setEnterprises(value: EnterpriseInfo[]): void {
        enterprises.value = value.map(item => ({ ...item, books: item.books.map(book => ({ ...book })) }));
        if (!enterprises.value.some(item => item.id === currentEnterpriseId.value)) {
            currentEnterpriseId.value = null;
            currentBookId.value = null;
        } else if (!books.value.some(book => book.id === currentBookId.value)) {
            currentBookId.value = books.value[0]?.id ?? null;
        }
    }

    function selectEnterprise(id: string): void {
        const enterprise = enterprises.value.find(item => item.id === id);
        if (!enterprise) return;
        currentEnterpriseId.value = enterprise.id;
        currentBookId.value = enterprise.books[0]?.id ?? null;
    }

    function selectBook(id: string): void {
        if (books.value.some(book => book.id === id)) currentBookId.value = id;
    }

    function setPermissions(value: string[]): void {
        permissions.value = [...new Set(value.map(permission => permission.trim().toLowerCase()).filter(Boolean))];
    }

    function can(permission: string): boolean {
        return permissions.value.includes(permission.trim().toLowerCase());
    }

    return { enterprises, currentEnterpriseId, currentBookId, currentEnterprise, currentBook, books, scopeKey, permissions, setEnterprises, selectEnterprise, selectBook, setPermissions, can };
}

export const useEnterpriseStore = defineStore('enterprise', () => createEnterpriseContext());
