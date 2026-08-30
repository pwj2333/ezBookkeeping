import type { PresetCategory } from '@/core/category.ts';

// ponytail: these presets target a small business; administrators can add their own categories after setup.
export const DEFAULT_EXPENSE_CATEGORIES: PresetCategory[] = [
    { name: '营业成本', categoryIconId: '1', color: 'ff6b22', subCategories: [
        { name: '采购成本', categoryIconId: '2', color: 'ff6b22' },
        { name: '外包服务', categoryIconId: '30', color: 'ff6b22' },
        { name: '项目实施', categoryIconId: '70', color: 'ff6b22' }
    ] },
    { name: '人力成本', categoryIconId: '100', color: '673ab7', subCategories: [
        { name: '工资薪酬', categoryIconId: '110', color: '673ab7' },
        { name: '社保公积金', categoryIconId: '170', color: '673ab7' },
        { name: '招聘费用', categoryIconId: '180', color: '673ab7' },
        { name: '员工福利', categoryIconId: '190', color: '673ab7' }
    ] },
    { name: '办公与场地', categoryIconId: '200', color: '000000', subCategories: [
        { name: '办公用品', categoryIconId: '210', color: '000000' },
        { name: '办公设备', categoryIconId: '230', color: '000000' },
        { name: '维修维护', categoryIconId: '250', color: '000000' },
        { name: '物业管理', categoryIconId: '260', color: '000000' },
        { name: '水电能源', categoryIconId: '270', color: '000000' },
        { name: '房租及工位', categoryIconId: '290', color: '000000' }
    ] },
    { name: '差旅交通', categoryIconId: '300', color: '009688', subCategories: [
        { name: '市内交通', categoryIconId: '310', color: '009688' },
        { name: '用车费用', categoryIconId: '320', color: '009688' },
        { name: '车辆费用', categoryIconId: '330', color: '009688' },
        { name: '火车机票', categoryIconId: '370', color: '009688' },
        { name: '住宿费用', categoryIconId: '390', color: '009688' }
    ] },
    { name: '行政与通信', categoryIconId: '400', color: '2196f3', subCategories: [
        { name: '通讯费', categoryIconId: '420', color: '2196f3' },
        { name: '软件及云服务', categoryIconId: '430', color: '2196f3' },
        { name: '快递及邮寄', categoryIconId: '480', color: '2196f3' }
    ] },
    { name: '市场与销售', categoryIconId: '500', color: 'ff2d55', subCategories: [
        { name: '广告推广', categoryIconId: '510', color: 'ff2d55' },
        { name: '业务招待', categoryIconId: '540', color: 'ff2d55' },
        { name: '会务活动', categoryIconId: '550', color: 'ff2d55' },
        { name: '销售佣金', categoryIconId: '560', color: 'ff2d55' },
        { name: '会员订阅', categoryIconId: '570', color: 'ff2d55' }
    ] },
    { name: '专业服务', categoryIconId: '600', color: 'cddc39', subCategories: [
        { name: '咨询顾问', categoryIconId: '610', color: 'cddc39' },
        { name: '培训费用', categoryIconId: '660', color: 'cddc39' },
        { name: '审计及认证', categoryIconId: '680', color: 'cddc39' }
    ] },
    { name: '税费与财务', categoryIconId: '900', color: 'ff9500', subCategories: [
        { name: '税费支出', categoryIconId: '910', color: 'ff9500' },
        { name: '银行手续费', categoryIconId: '930', color: 'ff9500' },
        { name: '保险费用', categoryIconId: '950', color: 'ff9500' },
        { name: '利息支出', categoryIconId: '970', color: 'ff9500' }
    ] },
    { name: '其他支出', categoryIconId: '1000', color: '8e8e93', subCategories: [
        { name: '其他经营支出', categoryIconId: '1010', color: '8e8e93' }
    ] }
];

export const DEFAULT_INCOME_CATEGORIES: PresetCategory[] = [
    { name: '主营业务收入', categoryIconId: '2000', color: 'ff6b22', subCategories: [
        { name: '产品销售', categoryIconId: '2010', color: 'ff6b22' },
        { name: '服务收入', categoryIconId: '2020', color: 'ff6b22' },
        { name: '项目收入', categoryIconId: '231', color: 'ff6b22' },
        { name: '技术服务', categoryIconId: '2080', color: 'ff6b22' }
    ] },
    { name: '其他业务收入', categoryIconId: '900', color: 'ff9500', subCategories: [
        { name: '租赁收入', categoryIconId: '2100', color: 'ff9500' },
        { name: '佣金收入', categoryIconId: '290', color: 'ff9500' },
        { name: '利息收入', categoryIconId: '970', color: 'ff9500' }
    ] },
    { name: '其他收入', categoryIconId: '1000', color: '8e8e93', subCategories: [
        { name: '政府补助', categoryIconId: '710', color: '8e8e93' },
        { name: '投资收益', categoryIconId: '564', color: '8e8e93' },
        { name: '资产处置收益', categoryIconId: '5200', color: '8e8e93' },
        { name: '其他营业外收入', categoryIconId: '3010', color: '8e8e93' }
    ] }
];

export const DEFAULT_TRANSFER_CATEGORIES: PresetCategory[] = [
    { name: '资金调拨', categoryIconId: '4000', color: 'ff6b22', subCategories: [
        { name: '银行账户调拨', categoryIconId: '900', color: 'ff6b22' },
        { name: '备用金调拨', categoryIconId: '980', color: 'ff6b22' },
        { name: '现金存取', categoryIconId: '981', color: 'ff6b22' }
    ] },
    { name: '借款与往来', categoryIconId: '950', color: 'ff9500', subCategories: [
        { name: '收到借款', categoryIconId: '910', color: 'ff9500' },
        { name: '发放借款', categoryIconId: '290', color: 'ff9500' },
        { name: '偿还借款', categoryIconId: '930', color: 'ff9500' },
        { name: '往来结算', categoryIconId: '5030', color: 'ff9500' }
    ] }
];
