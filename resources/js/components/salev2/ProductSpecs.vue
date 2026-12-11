<template>
  <div class="px-3 md:px-5 py-3 md:py-4 max-w-[1920px] mx-auto">
    <!-- Compact Sticky Filter Bar -->
    <div class="bg-white px-3 py-2.5 rounded-xl shadow-sm border border-slate-200/80 mb-3 sticky top-1 md:top-2 z-20">
      <div class="flex flex-wrap items-center gap-2">
        <div class="flex-1 min-w-[180px]">
          <el-input
            v-model="search"
            size="small"
            placeholder="Tìm mã / tên SP (cách nhau dấu phẩy, vd: ts123, ts124)"
            prefix-icon="el-icon-search"
            clearable
            @input="debouncedFetch"
            @keyup.enter.native="fetchProducts(1)">
          </el-input>
        </div>

        <div class="w-40 sm:w-48">
          <el-select
            v-model="filterType"
            size="small"
            placeholder="-- All Types --"
            clearable
            class="w-full"
            @change="fetchProducts(1)">
            <el-option v-for="t in productTypes" :key="t" :label="t" :value="t"></el-option>
          </el-select>
        </div>

        <div class="w-24">
          <el-select v-model="limit" size="small" class="w-full" @change="fetchProducts(1)">
            <el-option :value="120" label="120 / tr"></el-option>
            <el-option :value="240" label="240 / tr"></el-option>
            <el-option :value="500" label="500 / tr"></el-option>
          </el-select>
        </div>

        <el-button size="small" icon="el-icon-refresh-left" @click="resetFilters">Clear</el-button>

        <div class="text-xs text-slate-500 font-medium ml-auto hidden sm:block">
          <span v-if="total > 0">{{ from }}–{{ to }} / <b>{{ total }}</b> SP</span>
          <span v-else>0 SP</span>
          <span class="text-slate-400 ml-2">· Click vào thẻ để copy thông số</span>
        </div>
      </div>
    </div>

    <!-- Dense Multi-Column Grid -->
    <div v-loading="loading" class="min-h-[200px]">
      <div class="specs-grid">
        <div
          v-for="product in products"
          :key="product.id"
          @click="copySpec(product)"
          :title="'Click để copy: ' + buildCopyText(product)"
          :style="copiedId === product.id ? {} : getCardStyle(product)"
          class="group relative flex items-start gap-2 p-2 rounded-lg border transition-all duration-150 cursor-pointer select-none"
          :class="copiedId === product.id
            ? 'bg-emerald-600 border-emerald-700 ring-2 ring-emerald-400 shadow-md'
            : 'bg-white border-slate-200/90 hover:border-blue-400 hover:shadow-sm'">

          <!-- Thumbnail (if available) -->
          <img
            v-if="product.image_thumb_scale_url || product.path_thumb"
            :src="product.image_thumb_scale_url || product.path_thumb"
            @error="imgFallback($event, product.path_thumb)"
            alt=""
            loading="lazy"
            class="w-11 h-14 object-cover rounded shrink-0 bg-slate-100 border border-slate-100" />

          <!-- Product Code + Specs -->
          <div class="flex-1 min-w-0">
            <div class="flex items-center justify-between gap-1 mb-0.5">
              <div class="flex items-center gap-1.5 min-w-0">
                <span class="font-bold text-xs uppercase tracking-tight truncate"
                      :class="copiedId === product.id ? 'text-white' : 'text-slate-900'">
                  {{ product.name }}
                </span>
                <span class="text-[11px] font-semibold shrink-0"
                      :class="copiedId === product.id ? 'text-emerald-100' : 'text-blue-600'">
                  {{ formatPriceK(product.price) }}
                </span>
              </div>

              <span
                v-if="copiedId === product.id"
                class="text-[10px] font-bold text-emerald-700 bg-white px-1.5 py-0.5 rounded shrink-0 shadow-sm">
                ✓ Đã copy
              </span>
              <span
                v-else-if="product.status && product.status !== 'AVAILABLE'"
                class="text-[9px] font-bold px-1 py-0.5 rounded shrink-0 uppercase"
                :class="product.status === 'SOLD' ? 'bg-rose-100 text-rose-700' : 'bg-amber-100 text-amber-700'">
                {{ product.status === 'ON_HOLD' ? 'HOLD' : product.status }}
              </span>
            </div>

            <div
              v-if="product.size_formatted"
              class="text-xs font-semibold leading-snug break-words"
              :class="copiedId === product.id ? 'text-white' : 'text-slate-700'">
              {{ product.size_formatted }}
            </div>
            <div v-else class="text-[11px] italic"
                 :class="copiedId === product.id ? 'text-emerald-100' : 'text-slate-400'">
              Chưa có thông số
            </div>
          </div>
        </div>
      </div>

      <div v-if="!products.length && !loading" class="text-center py-16 bg-white rounded-2xl border border-dashed border-slate-200 mt-2">
        <i class="el-icon-search text-3xl text-slate-300 mb-2 block"></i>
        <p class="text-sm text-slate-400 font-medium">Không tìm thấy sản phẩm nào</p>
      </div>

      <!-- Pagination -->
      <div v-if="total > limit" class="mt-4 flex justify-center pb-4">
        <el-pagination
          background
          layout="prev, pager, next"
          :current-page.sync="page"
          :total="total"
          :page-size="limit"
          @current-change="handlePageChange">
        </el-pagination>
      </div>
    </div>
  </div>
</template>

<script>
export default {
  name: 'ProductSpecs',
  data() {
    return {
      products: [],
      loading: false,
      total: 0,
      from: 0,
      to: 0,
      page: 1,
      limit: 120,
      search: '',
      filterType: '',
      copiedId: null,
      copyTimer: null,
      productTypes: ['TROUSERS', 'JACKET', 'SHIRT', 'BLAZER', 'TIE', 'GILE', 'BELT', 'POLO SHIRT', 'HAT', 'SUIT']
    };
  },
  mounted() {
    this.fetchProducts(1);
  },
  beforeDestroy() {
    if (this.copyTimer) clearTimeout(this.copyTimer);
  },
  methods: {
    async fetchProducts(page = 1) {
      this.page = page;
      this.loading = true;
      try {
        const params = {
          page,
          limit: this.limit,
          search: this.search,
          type: this.filterType,
          sort: 'v1',
          include_empty_thumb: 'true'
        };
        const res = await axios.get('/salev2/api/products', { params });
        this.products = res.data.data || [];
        this.total = res.data.total || 0;
        this.from = this.total > 0 ? (res.data.from || 1) : 0;
        this.to = res.data.to || 0;
      } catch (err) {
        console.error(err);
        this.$message.error('Không tải được danh sách sản phẩm');
      } finally {
        this.loading = false;
      }
    },
    debouncedFetch: _.debounce(function () {
      this.fetchProducts(1);
    }, 350),
    handlePageChange(page) {
      this.fetchProducts(page);
      const mainEl = document.querySelector('main');
      if (mainEl) mainEl.scrollTop = 0;
      window.scrollTo({ top: 0, behavior: 'smooth' });
    },
    resetFilters() {
      this.search = '';
      this.filterType = '';
      this.fetchProducts(1);
    },
    formatPriceK(price) {
      if (!price) return '0k';
      const k = price / 1000;
      return `${Number.isInteger(k) ? k : k.toFixed(1)}k`;
    },
    getCardStyle(product) {
      const matches = String((product && product.name) || '').match(/\d+/g);
      if (!matches || !matches.length) return {};
      const num = parseInt(matches[matches.length - 1], 10);
      if (isNaN(num)) return {};
      const bucket = Math.floor(num / 100);
      const palette = [
        { backgroundColor: '#f3e8ff', borderColor: '#d8b4fe' }, // tím nhạt
        { backgroundColor: '#e0f2fe', borderColor: '#7dd3fc' }, // xanh dương nhạt
        { backgroundColor: '#fef9c3', borderColor: '#fde047' }, // vàng nhạt
        { backgroundColor: '#dcfce7', borderColor: '#86efac' }, // xanh lá nhạt
        { backgroundColor: '#fce7f3', borderColor: '#f9a8d4' }, // hồng nhạt
        { backgroundColor: '#ffedd5', borderColor: '#fdba74' }, // cam nhạt
        { backgroundColor: '#ccfbf1', borderColor: '#5eead4' }, // ngọc nhạt
        { backgroundColor: '#e0e7ff', borderColor: '#a5b4fc' }, // chàm nhạt
        { backgroundColor: '#fee2e2', borderColor: '#fca5a5' }, // đỏ nhạt
        { backgroundColor: '#ecfccb', borderColor: '#bef264' }  // xanh bơ nhạt
      ];
      return palette[Math.abs(bucket) % palette.length];
    },
    buildCopyText(product) {
      const name = (product.name || '').trim();
      const spec = (product.size_formatted || '').trim();
      return spec ? `${name} ${spec}` : name;
    },
    async copySpec(product) {
      const text = this.buildCopyText(product);
      if (!text) return;

      let ok = false;
      if (navigator.clipboard && navigator.clipboard.writeText) {
        try {
          await navigator.clipboard.writeText(text);
          ok = true;
        } catch (e) {
          ok = false;
        }
      }
      if (!ok) {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        try {
          ok = document.execCommand('copy');
        } catch (e) {
          ok = false;
        }
        document.body.removeChild(ta);
      }

      if (ok) {
        this.copiedId = product.id;
        this.$message.success({ message: `Đã copy: ${text}`, duration: 1500 });
      } else {
        this.$message.error('Không thể copy vào clipboard');
      }
    }
  }
};
</script>

<style scoped>
.specs-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(175px, 1fr));
  gap: 8px;
}

@media (min-width: 640px) {
  .specs-grid {
    grid-template-columns: repeat(auto-fill, minmax(215px, 1fr));
  }
}
</style>
