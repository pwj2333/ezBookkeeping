<template>
    <section class="enterprise-page">
        <header class="enterprise-header">
            <div>
                <p class="eyebrow">Enterprise accounting</p>
                <h1>{{ pageTitle }}</h1>
                <p v-if="enterpriseStore.currentEnterprise">{{ enterpriseStore.currentEnterprise.name }} / {{ enterpriseStore.currentBook?.name || 'No book selected' }}</p>
            </div>
            <div class="scope-controls">
                <label>Enterprise <select :value="enterpriseStore.currentEnterpriseId || ''" @change="selectEnterprise">
                    <option disabled value="">Select enterprise</option>
                    <option v-for="enterprise in enterpriseStore.enterprises" :key="enterprise.id" :value="enterprise.id">{{ enterprise.name }}</option>
                </select></label>
                <label>Book <select :value="enterpriseStore.currentBookId || ''" @change="selectBook">
                    <option disabled value="">Select book</option>
                    <option v-for="book in enterpriseStore.books" :key="book.id" :value="book.id">{{ book.name }}</option>
                </select></label>
            </div>
        </header>

        <nav class="enterprise-nav" aria-label="Enterprise navigation">
            <router-link v-for="item in navigation" :key="item.key" :to="item.path">{{ item.label }}</router-link>
        </nav>

        <div v-if="isWorkbench" class="workbench-grid">
            <article><strong>Pending approval</strong><span>3</span></article>
            <article><strong>Pending completion</strong><span>5</span></article>
            <article><strong>Recent operations</strong><span>12</span></article>
        </div>

        <form v-else-if="isExpenses" class="expense-form" @submit.prevent="submitExpense">
            <label>Expense date <input type="date" v-model="expenseDate" required /></label>
            <div class="expense-details">
                <div v-for="(detail, index) in details" :key="index" class="expense-row">
                    <input v-model="detail.description" placeholder="Description" required />
                    <input v-model.number="detail.amount" type="number" min="0" step="0.01" placeholder="Amount" required />
                    <input v-model.number="detail.taxRate" type="number" min="0" max="1" step="0.01" placeholder="Tax rate" />
                    <input type="file" :aria-label="`Attachment ${index + 1}`" @change="onAttachment(detail, $event)" />
                    <button type="button" @click="removeDetail(index)" :disabled="details.length === 1">Remove</button>
                </div>
            </div>
            <button type="button" @click="addDetail">Add detail</button>
            <output>Total {{ total.toFixed(2) }}</output>
            <button type="submit" :disabled="!enterpriseStore.can('expense:create')">Submit for approval</button>
            <p v-if="submitted" role="status">Submitted for approval.</p>
        </form>
        <p v-else class="enterprise-placeholder">{{ pageTitle }} is scoped to the selected enterprise and book.</p>
    </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue';
import { useRoute } from 'vue-router';

import { calculateExpenseTotal, type ExpenseDetail } from '@/models/enterprise.ts';
import { useEnterpriseStore } from '@/stores/enterprise.ts';
import { visibleEnterpriseNavigation } from '@/lib/enterprise.ts';

const route = useRoute();
const enterpriseStore = useEnterpriseStore();
const details = ref<ExpenseDetail[]>([{ description: '', amount: 0, taxRate: 0 }]);
const expenseDate = ref('');
const submitted = ref(false);
const navigation = computed(() => visibleEnterpriseNavigation(enterpriseStore.permissions));
const pageTitle = computed(() => String(route.meta['title'] || 'Enterprise'));
const isWorkbench = computed(() => route.path.endsWith('/workbench'));
const isExpenses = computed(() => route.path.endsWith('/expenses'));
const total = computed(() => calculateExpenseTotal(details.value));

function selectEnterprise(event: Event): void { enterpriseStore.selectEnterprise((event.target as HTMLSelectElement).value); }
function selectBook(event: Event): void { enterpriseStore.selectBook((event.target as HTMLSelectElement).value); }
function addDetail(): void { details.value.push({ description: '', amount: 0, taxRate: 0 }); }
function removeDetail(index: number): void { if (details.value.length > 1) details.value.splice(index, 1); }
function onAttachment(detail: ExpenseDetail, event: Event): void {
    detail.attachment = (event.target as HTMLInputElement).files?.[0]?.name;
}
function submitExpense(): void { submitted.value = true; }
</script>

<style scoped>
.enterprise-page { max-width: 1100px; margin: 0 auto; padding: 1.5rem; }
.enterprise-header { display: flex; justify-content: space-between; gap: 1rem; flex-wrap: wrap; }
.eyebrow { text-transform: uppercase; letter-spacing: .08em; font-size: .75rem; }
.scope-controls, .expense-row { display: flex; gap: .5rem; flex-wrap: wrap; align-items: center; }
label { display: grid; gap: .25rem; }
select, input, button { min-height: 2.4rem; padding: .35rem .55rem; }
.enterprise-nav { display: flex; gap: .4rem; flex-wrap: wrap; border-block: 1px solid #ddd; padding: .75rem 0; margin: 1.25rem 0; }
.enterprise-nav a { color: inherit; padding: .35rem .5rem; }
.workbench-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 1rem; }
.workbench-grid article { border: 1px solid #ddd; padding: 1rem; display: grid; gap: .5rem; }
.workbench-grid span { font-size: 1.8rem; }
.expense-form, .expense-details { display: grid; gap: .75rem; }
.expense-row { border-block-end: 1px solid #ddd; padding-block-end: .75rem; }
output { font-weight: 600; }
@media (max-width: 600px) { .enterprise-page { padding: 1rem; } .expense-row > * { flex: 1 1 100%; } }
</style>
