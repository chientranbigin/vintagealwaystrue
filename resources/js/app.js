// Map global CDN variables if they use different names
const ElementUI = window.ELEMENT;
const VueRouter = window.VueRouter;
const VueApexCharts = window.VueApexCharts;
const axios = window.axios;

if (typeof Vue !== 'undefined') {
    if (typeof VueRouter !== 'undefined') Vue.use(VueRouter);
    if (typeof ElementUI !== 'undefined') Vue.use(ElementUI);
    if (typeof VueApexCharts !== 'undefined') Vue.component('apexchart', VueApexCharts);
}

// Shared <img @error> handler: switch to the fallback image at most once, then hide the image.
// A plain `e.target.src = fallback` retries forever when the fallback also 404s (~10 requests/s
// per broken image), which flooded Cloudinary with millions of requests.
if (typeof Vue !== 'undefined') {
    Vue.mixin({
        methods: {
            imgFallback(e, fallback) {
                const img = e && e.target;
                if (!img) return;
                const current = img.currentSrc || img.src;
                if (!fallback || current === fallback || img.dataset.imgFallback === current) {
                    img.style.visibility = 'hidden';
                    img.onload = () => { img.style.visibility = ''; }; // element reused for another product
                    return;
                }
                img.dataset.imgFallback = fallback;
                img.src = fallback;
            },
            // Image links from the API carry Cloudinary's f_auto,q_auto (WebP, compressed) for
            // display. Copy / share / download must hand over the untouched original instead.
            originalImg(url) {
                return typeof url === 'string' ? url.replace('/image/upload/f_auto,q_auto/', '/image/upload/') : url;
            }
        }
    });
}

// Components
import Dashboard from './components/salev2/Dashboard.vue';
import ProductVault from './components/salev2/ProductVault.vue';
import OrderManager from './components/salev2/OrderManager.vue';
import SmartUpload from './components/salev2/SmartUpload.vue';
import CustomerManager from './components/salev2/CustomerManager.vue';
import OrderCreate from './components/salev2/OrderCreate.vue';
import ProductCreate from './components/salev2/ProductCreate.vue';
import FacebookPostCreator from './components/salev2/FacebookPostCreator.vue';
const ProductEdit = require('./components/salev2/ProductEdit.vue').default;
const OrderEdit = require('./components/salev2/OrderEdit.vue').default;
const ExpenseManager = require('./components/salev2/ExpenseManager.vue').default;
const ServiceUsage = require('./components/salev2/ServiceUsage.vue').default;
const ProductBatchUpload = require('./components/salev2/ProductBatchUpload.vue').default;
const UploadSessions = require('./components/salev2/UploadSessions.vue').default;
const CopilotView = require('./components/salev2/CopilotView.vue').default;

const routes = [
    { path: '/salev2', component: Dashboard },
    { path: '/salev2/products', component: ProductVault, name: 'product-vault' },
    { path: '/salev2/orders', component: OrderManager, name: 'order-manager' },
    { path: '/salev2/upload', component: ProductBatchUpload, name: 'smart-upload' },
    { path: '/salev2/upload-sessions', component: UploadSessions, name: 'upload-sessions' },
    { path: '/salev2/facebook-post', component: FacebookPostCreator, name: 'facebook-post' },
    { path: '/salev2/copilot', component: CopilotView, name: 'copilot' },
    { path: '/salev2/customers', component: CustomerManager, name: 'customer-manager' },
    { path: '/salev2/order/create', name: 'order-create', component: OrderCreate },
    { path: '/salev2/order/:id/edit', name: 'order-edit', component: OrderEdit },
    { path: '/salev2/product/create', name: 'product-create', component: ProductCreate },
    { path: '/salev2/product/:id/edit', name: 'product-edit', component: ProductEdit },
    { path: '/salev2/expenses', component: ExpenseManager, name: 'expense-manager' },
    { path: '/salev2/service-usage', component: ServiceUsage, name: 'service-usage' },
    { path: '*', redirect: '/salev2' }
];

const router = new VueRouter({
    mode: 'history',
    routes
});

// CSRF for axios
axios.defaults.headers.common['X-Requested-With'] = 'XMLHttpRequest';
let token = document.head.querySelector('meta[name="csrf-token"]');
if (token) {
    axios.defaults.headers.common['X-CSRF-TOKEN'] = token.content;
}

const app = new Vue({
    el: '#app',
    router,
    data: {
        desktopMoreOpen: false,
        mobileMoreOpen: false
    },
    computed: {
        isDesktopMoreActive() {
            const p = this.$route ? this.$route.path : '';
            return [
                '/salev2/order/create',
                '/salev2/customers',
                '/salev2/upload',
                '/salev2/facebook-post'
            ].includes(p);
        },
        isMobileMoreActive() {
            const p = this.$route ? this.$route.path : '';
            return [
                '/salev2',
                '/salev2/customers',
                '/salev2/upload',
                '/salev2/facebook-post'
            ].includes(p);
        }
    },
    watch: {
        $route() {
            this.desktopMoreOpen = false;
            this.mobileMoreOpen = false;
        }
    },
    mounted() {
        document.addEventListener('click', this.closeMenus);
    },
    beforeDestroy() {
        document.removeEventListener('click', this.closeMenus);
    },
    methods: {
        closeMenus() {
            this.desktopMoreOpen = false;
            this.mobileMoreOpen = false;
        }
    }
});
