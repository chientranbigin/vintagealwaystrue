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
            },
            // Share Main / Share Detail only: a lighter JPEG (max 1600px wide, q_auto:low) instead of
            // the full original, so sharing is fast. URLs that already carry a transform are kept.
            shareImg(url) {
                const orig = this.originalImg(url);
                if (typeof orig !== 'string') return orig;
                const parts = orig.split('/image/upload/');
                if (parts.length !== 2 || !orig.includes('res.cloudinary.com')) return orig;
                const first = parts[1].split('/')[0];
                if (/^[a-z]{1,3}_/.test(first)) return orig;
                return parts[0] + '/image/upload/c_limit,w_1600,q_auto:low,f_jpg/' + parts[1];
            },
            // Fetch images and open the native share sheet. Browsers only allow navigator.share()
            // within a few seconds of a tap; downloading several photos often takes longer, which
            // fails with "Must be handling a user gesture". In that case the files are kept and a
            // "Share" button is shown: tapping it shares immediately (a fresh gesture).
            async shareImageFiles(items, emptyMsg) {
                if (!navigator.share) {
                    alert('Trình duyệt không hỗ trợ share (cần HTTPS, Safari/Chrome trên điện thoại).');
                    return;
                }
                items = (items || []).filter(it => it && it.url);
                if (!items.length) { this.$message.warning(emptyMsg || 'Không có ảnh để share'); return; }
                const loading = this.$loading({ lock: true, text: 'Đang tải ảnh...', background: 'rgba(255,255,255,0.7)' });
                let files = [];
                try {
                    const results = await Promise.all(items.map(async (it) => {
                        try {
                            const r = await fetch(it.url);
                            if (!r.ok) return null;
                            return new File([await r.blob()], it.name, { type: 'image/jpeg' });
                        } catch (e) { return null; }
                    }));
                    files = results.filter(Boolean);
                } finally {
                    loading.close();
                }
                if (!files.length) { this.$message.warning('Không tải được ảnh'); return; }
                const data = { files };
                if (navigator.canShare && !navigator.canShare(data)) {
                    alert('Trình duyệt không share được các file này (quá nhiều hoặc sai định dạng).');
                    return;
                }
                try {
                    await navigator.share(data);
                } catch (err) {
                    if (err.name === 'AbortError') return;
                    if (err.name === 'NotAllowedError') { this.showShareButton(data); return; }
                    alert('Share failed: ' + err.message);
                }
            },
            showShareButton(data) {
                const old = document.getElementById('share-ready-overlay');
                if (old) old.remove();
                const n = data.files.length;
                const overlay = document.createElement('div');
                overlay.id = 'share-ready-overlay';
                overlay.style.cssText = 'position:fixed;inset:0;z-index:5000;background:rgba(15,23,42,.55);display:flex;align-items:center;justify-content:center;padding:16px';
                overlay.innerHTML = '<div style="background:#fff;border-radius:16px;padding:20px;width:100%;max-width:320px;text-align:center;font-family:inherit">'
                    + '<div style="font-weight:700;font-size:16px;color:#0f172a">Ảnh đã sẵn sàng</div>'
                    + '<div style="font-size:13px;color:#64748b;margin:6px 0 16px">Bấm nút bên dưới để mở share</div>'
                    + '<button type="button" data-act="share" style="width:100%;height:44px;border:0;border-radius:12px;background:#2563eb;color:#fff;font-weight:700;font-size:15px">Share ' + n + ' ảnh</button>'
                    + '<button type="button" data-act="cancel" style="width:100%;height:40px;border:0;background:none;color:#64748b;margin-top:6px;font-size:14px">Huỷ</button>'
                    + '</div>';
                const close = () => overlay.remove();
                overlay.addEventListener('click', (e) => {
                    const act = e.target && e.target.getAttribute && e.target.getAttribute('data-act');
                    if (act === 'share') {
                        close();
                        // Called synchronously inside the tap handler, so the browser allows it.
                        navigator.share(data).catch((err) => {
                            if (err.name !== 'AbortError') alert('Share failed: ' + err.message);
                        });
                    } else if (act === 'cancel' || e.target === overlay) {
                        close();
                    }
                });
                document.body.appendChild(overlay);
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
const ProductSpecs = require('./components/salev2/ProductSpecs.vue').default;
const FacebookAdsManager = require('./components/salev2/FacebookAdsManager.vue').default;

const routes = [
    { path: '/salev2', component: Dashboard },
    { path: '/salev2/products', component: ProductVault, name: 'product-vault' },
    { path: '/salev2/product-specs', component: ProductSpecs, name: 'product-specs' },
    { path: '/salev2/orders', component: OrderManager, name: 'order-manager' },
    { path: '/salev2/upload', component: ProductBatchUpload, name: 'smart-upload' },
    { path: '/salev2/upload-sessions', component: UploadSessions, name: 'upload-sessions' },
    { path: '/salev2/facebook-post', component: FacebookPostCreator, name: 'facebook-post' },
    { path: '/salev2/fb-ads', component: FacebookAdsManager, name: 'fb-ads' },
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
                '/salev2/product-specs',
                '/salev2/customers',
                '/salev2/upload',
                '/salev2/facebook-post',
                '/salev2/fb-ads'
            ].includes(p);
        },
        isMobileMoreActive() {
            const p = this.$route ? this.$route.path : '';
            return [
                '/salev2',
                '/salev2/product-specs',
                '/salev2/customers',
                '/salev2/upload',
                '/salev2/facebook-post',
                '/salev2/fb-ads'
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
