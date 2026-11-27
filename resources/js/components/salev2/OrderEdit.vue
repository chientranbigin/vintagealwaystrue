<template>
  <div class="px-4 md:px-6 py-8">
     <div class="flex justify-between items-center mb-6">
       <div>
         <h1 class="text-3xl font-bold text-gray-900 tracking-tight">Edit Order</h1>
         <p class="text-slate-500 mt-1">Update order details, products, and status</p>
       </div>
       <el-button @click="$router.push('/salev2/orders')" icon="el-icon-back" circle></el-button>
     </div>

     <div v-loading="loading">
         <div class="grid grid-cols-1 lg:grid-cols-3 gap-6" v-if="order">
             
             <!-- Left: Customer & Status -->
             <div class="space-y-6">
                 <div class="bg-white p-6 rounded-2xl shadow-sm border border-slate-100">
                     <div class="flex justify-between items-center mb-4">
                         <h2 class="font-bold text-slate-800 text-lg">Customer Info</h2>
                         <el-button size="mini" type="primary" plain icon="el-icon-document-copy" @click="copyOrderInfo(order)">Copy thông tin đơn</el-button>
                     </div>
                     <div class="space-y-4">
                         <div>
                             <label class="block text-slate-400 font-bold text-xs uppercase mb-1">Name</label>
                             <el-input v-model="order.name"></el-input>
                         </div>
                         <div>
                             <label class="block text-slate-400 font-bold text-xs uppercase mb-1">Phone</label>
                             <el-input v-model="order.phone"></el-input>
                         </div>
                         <div>
                             <label class="block text-slate-400 font-bold text-xs uppercase mb-1">Address</label>
                             <el-input type="textarea" v-model="order.address" :rows="2"></el-input>
                         </div>
                         <div>
                             <label class="block text-slate-400 font-bold text-xs uppercase mb-1">Note</label>
                             <el-input type="textarea" v-model="order.note" :rows="2" placeholder="Internal note..."></el-input>
                         </div>
                         <div>
                             <label class="block text-slate-400 font-bold text-xs uppercase mb-1">Public Description</label>
                             <el-input type="textarea" v-model="order.desc" :rows="2" placeholder="Public note..."></el-input>
                         </div>
                     </div>
                 </div>

                 <div class="bg-white p-6 rounded-2xl shadow-sm border border-slate-100">
                     <h2 class="font-bold text-slate-800 text-lg mb-4">Order Settings</h2>
                     <div class="space-y-4">
                         <div>
                             <label class="block text-slate-400 font-bold text-xs uppercase mb-1">Status</label>
                             <el-select v-model="order.status" class="w-full">
                                 <el-option value="NEW" label="NEW"></el-option>
                                 <el-option value="ON HOLD" label="ON HOLD"></el-option>
                                 <el-option value="A SHIP NOW" label="A SHIP NOW"></el-option>
                                 <el-option value="COMPLETED" label="COMPLETED"></el-option>
                                 <el-option value="CANCELED" label="CANCELED"></el-option>
                             </el-select>
                         </div>
                         <div class="space-y-2">
                             <div class="flex items-center justify-between gap-2">
                                 <div class="flex items-center gap-2">
                                     <el-switch v-model="order.is_freeship" active-color="#13ce66" @change="handleFreeshipChange"></el-switch>
                                     <span class="text-sm font-medium">Free Shipping</span>
                                 </div>
                                 <el-input-number
                                     v-if="order.is_freeship"
                                     v-model="order.shipping_fee"
                                     :min="0"
                                     :step="5000"
                                     size="mini"
                                     controls-position="right"
                                     class="w-32"
                                 ></el-input-number>
                             </div>
                         </div>
                         <div class="flex items-center gap-2">
                             <el-switch v-model="order.is_paid" active-color="#13ce66"></el-switch>
                             <span class="text-sm font-medium">Paid in Full</span>
                         </div>
                     </div>
                 </div>
             </div>

             <!-- Middle: Products -->
             <div class="lg:col-span-2 space-y-6">
                 <div class="bg-white p-6 rounded-2xl shadow-sm border border-slate-100">
                     <div class="flex justify-between items-center mb-4">
                        <h2 class="font-bold text-slate-800 text-lg">Products</h2>
                        <el-button type="text" icon="el-icon-plus" @click="showProductSelector = true">Add Product</el-button>
                     </div>
                     
                     <!-- Selected Products List -->
                     <div class="space-y-3">
                         <div v-for="(p, index) in order.products" :key="p.id" class="flex gap-4 p-3 bg-slate-50 rounded-xl border border-slate-100 relative group">
                            <img :src="p.image_thumb_scale_url || p.path_thumb" class="w-16 h-20 object-contain bg-white rounded border border-slate-200" @error="imgFallback($event, p.path_thumb)">
                             <div class="flex-1">
                                 <div class="flex justify-between items-start">
                                     <div>
                                         <h4 class="font-bold text-slate-800">{{ p.name }}</h4>
                                         <span class="text-[10px] text-slate-500 font-bold uppercase">{{ p.type }}</span>
                                     </div>
                                     <el-input-number v-model="p.price" :step="10000" size="mini" controls-position="right" class="w-28"></el-input-number>
                                 </div>
                                 <div class="mt-2 text-xs text-slate-500">
                                     <span v-for="s in p.sizes" :key="s.name" class="mr-2">{{ s.name }}: {{ Math.floor(s.value) }}</span>
                                 </div>
                             </div>
                             <button @click="removeProduct(index)" class="absolute -top-2 -right-2 bg-red-500 text-white rounded-full w-6 h-6 flex items-center justify-center shadow-sm opacity-0 group-hover:opacity-100 transition-opacity">
                                 <i class="el-icon-close font-bold text-xs"></i>
                             </button>
                         </div>
                         <div v-if="!order.products.length" class="text-center py-8 text-slate-400 italic">No products selected</div>
                     </div>

                     <!-- Financials -->
                      <div class="mt-6 pt-6 border-t border-slate-100 space-y-3">
                         <div class="flex justify-between text-sm">
                             <span class="text-slate-500">Subtotal</span>
                             <span class="font-bold">{{ formatPrice(subtotal) }}</span>
                         </div>
                         <div class="flex justify-between text-sm items-center">
                             <span class="text-slate-500">Additional Fee</span>
                             <el-input-number v-model="order.additional_amount" :step="10000" size="mini" controls-position="right" class="w-32"></el-input-number>
                         </div>
                         <div class="flex justify-between items-center text-sm">
                             <div class="flex items-center gap-2">
                                 <span class="text-slate-500">Discount</span>
                                 <div class="inline-flex rounded-md p-0.5 bg-slate-100 border border-slate-200">
                                     <button type="button" 
                                             @click="setDiscountType('amount')" 
                                             :class="discountType === 'amount' ? 'bg-white text-blue-600 shadow-sm font-bold' : 'text-slate-500 hover:text-slate-700'" 
                                             class="px-2 py-0.5 text-xs rounded transition-all">
                                         VND
                                     </button>
                                     <button type="button" 
                                             @click="setDiscountType('percent')" 
                                             :class="discountType === 'percent' ? 'bg-white text-blue-600 shadow-sm font-bold' : 'text-slate-500 hover:text-slate-700'" 
                                             class="px-2 py-0.5 text-xs rounded transition-all">
                                         %
                                     </button>
                                 </div>
                             </div>
                             <div class="flex items-center gap-1.5">
                                 <template v-if="discountType === 'percent'">
                                     <span v-if="order.freeship_amount" class="text-xs font-semibold text-red-500 mr-1">-{{ formatPrice(order.freeship_amount) }}</span>
                                     <el-input-number v-model="discountPercent" :min="0" :max="100" :step="5" size="mini" controls-position="right" class="w-24" @change="recalcFromPercent"></el-input-number>
                                     <span class="text-xs font-bold text-slate-500">%</span>
                                 </template>
                                 <template v-else>
                                     <span v-if="order.freeship_amount && subtotal" class="text-[11px] text-slate-400 font-medium mr-1">({{ percentOfSubtotal }}%)</span>
                                     <el-input-number v-model="order.freeship_amount" :min="0" :step="10000" size="mini" controls-position="right" class="w-32"></el-input-number>
                                 </template>
                             </div>
                         </div>
                         <div class="flex justify-between text-sm items-center">
                             <span class="text-slate-500">Deposit</span>
                             <el-input-number v-model="order.deposit_amount" :step="10000" size="mini" controls-position="right" class="w-32"></el-input-number>
                         </div>
                         <div v-if="order.is_freeship" class="flex justify-between text-sm items-center">
                             <span class="text-slate-500">Freeship Cost (Shop chịu)</span>
                             <el-input-number v-model="order.shipping_fee" :min="0" :step="5000" size="mini" controls-position="right" class="w-32"></el-input-number>
                         </div>
                         <div class="flex justify-between text-lg font-black text-slate-900 pt-3 border-t border-dashed border-slate-200">
                             <span>Total</span>
                             <span>{{ formatPrice(totalAmount) }}</span>
                         </div>
                         <div v-if="order.is_freeship" class="flex justify-between text-base font-bold text-emerald-600">
                             <span>Final Amount (Thực nhận)</span>
                             <span>{{ formatPrice(finalAmount) }}</span>
                         </div>
                         <div class="flex justify-between text-base font-bold text-blue-600">
                             <span>Viettel Amount</span>
                             <span>{{ formatPrice(viettelAmount) }}</span>
                         </div>
                      </div>
                 </div>

                 <!-- Action -->
                  <div class="flex justify-end gap-3 pt-4">
                     <el-button @click="$router.push('/salev2/orders')">Cancel</el-button>
                     <el-button type="primary" :loading="submitting" @click="saveOrder" class="px-8 shadow-lg shadow-blue-200">Save Changes</el-button>
                 </div>
             </div>
         </div>
     </div>

     <!-- Product Selector Dialog -->
    <el-dialog title="Add Products" :visible.sync="showProductSelector" width="90%" custom-class="mobile-dialog">
        <div class="mb-4">
            <el-input v-model="productSearch" placeholder="Search by name..." prefix-icon="el-icon-search" @input="debouncedSearch"></el-input>
        </div>
        <div class="grid grid-cols-2 md:grid-cols-4 gap-3 max-h-[60vh] overflow-y-auto">
            <div v-for="p in availableProducts" :key="p.id" 
                 class="border rounded-lg p-2 cursor-pointer hover:border-blue-500 transition-colors relative"
                 @click="toggleProductSelect(p)">
                <img :src="p.image_thumb_scale_url || p.path_thumb" class="w-full aspect-[3/4] object-contain bg-slate-50 mb-2" @error="imgFallback($event, p.path_thumb)">
                <p class="font-bold text-xs text-center">{{ p.name }}</p>
                <div v-if="isProductSelected(p.id)" class="absolute inset-0 bg-blue-500/20 border-2 border-blue-500 rounded-lg flex items-center justify-center">
                    <i class="el-icon-check text-white bg-blue-500 rounded-full p-1"></i>
                </div>
            </div>
        </div>
        <span slot="footer">
            <el-button @click="showProductSelector = false">Done</el-button>
        </span>
    </el-dialog>
  </div>
</template>

<script>
export default {
    name: 'OrderEdit',
    data() {
        return {
            loading: false,
            submitting: false,
            order: null,
            discountType: 'amount',
            discountPercent: 0,
            showProductSelector: false,
            productSearch: '',
            availableProducts: [],
            additionalProds: []
        }
    },
    computed: {
        subtotal() {
            if (!this.order) return 0;
            return this.order.products.reduce((sum, p) => sum + p.price, 0);
        },
        percentOfSubtotal() {
            if (!this.subtotal || !this.order || !this.order.freeship_amount) return 0;
            return Math.round((this.order.freeship_amount / this.subtotal) * 100);
        },
        totalAmount() {
            if (!this.order) return 0;
            let total = this.subtotal + (Number(this.order.additional_amount) || 0) - (Number(this.order.freeship_amount) || 0);
            return total > 0 ? total : 0;
        },
        finalAmount() {
            if (!this.order) return 0;
            const shipFee = this.order.is_freeship ? (Number(this.order.shipping_fee) || 0) : 0;
            const finalAmt = this.totalAmount - shipFee;
            return finalAmt > 0 ? finalAmt : 0;
        },
        viettelAmount() {
            if (!this.order) return 0;
            if (this.order.is_paid) return 0;
            const cod = this.totalAmount - (Number(this.order.deposit_amount) || 0);
            return cod > 0 ? cod : 0;
        }
    },
    watch: {
        subtotal() {
            if (this.discountType === 'percent') {
                this.recalcFromPercent();
            }
        }
    },
    mounted() {
        this.fetchOrder();
        this.fetchAvailableProducts();
    },
    methods: {
        handleFreeshipChange(val) {
            if (!this.order) return;
            if (val) {
                if (!this.order.shipping_fee) {
                    this.$set(this.order, 'shipping_fee', 15000);
                }
            } else {
                this.$set(this.order, 'shipping_fee', 0);
            }
        },
        setDiscountType(type) {
            this.discountType = type;
            if (type === 'percent') {
                if (this.subtotal > 0 && this.order && this.order.freeship_amount > 0) {
                    this.discountPercent = Math.round((this.order.freeship_amount / this.subtotal) * 100);
                } else if (this.order && !this.order.freeship_amount) {
                    this.discountPercent = 0;
                }
                this.recalcFromPercent();
            }
        },
        recalcFromPercent() {
            if (!this.order) return;
            const pct = Number(this.discountPercent) || 0;
            this.order.freeship_amount = Math.round((this.subtotal * pct) / 100);
        },
        formatPrice(val) {
            return new Intl.NumberFormat('vi-VN', { style: 'currency', currency: 'VND', maximumFractionDigits: 0 }).format(val);
        },
        async fetchOrder() {
            this.loading = true;
            try {
                const id = this.$route.params.id;
                const res = await axios.get(`/salev2/api/order/${id}`);
                this.order = res.data;
                // Ensure array fields and deduplicate
                const rawProducts = this.order.products || [];
                const seen = new Set();
                const uniqueProds = [];
                for (const p of rawProducts) {
                    const pid = Number(p.id);
                    if (pid && !seen.has(pid)) {
                        seen.add(pid);
                        uniqueProds.push(p);
                    }
                }
                this.$set(this.order, 'products', uniqueProds);
                // Ensure number fields for EL input (reactive)
                this.$set(this.order, 'additional_amount', parseFloat(this.order.additional_amount || 0));
                this.$set(this.order, 'freeship_amount', parseFloat(this.order.freeship_amount || 0));
                this.$set(this.order, 'shipping_fee', parseFloat(this.order.shipping_fee || (this.order.is_freeship ? 15000 : 0)));
                this.$set(this.order, 'deposit_amount', parseFloat(this.order.deposit_amount || 0));
                if (this.subtotal > 0 && this.order.freeship_amount > 0) {
                    this.discountPercent = Math.round((this.order.freeship_amount / this.subtotal) * 100);
                }
            } catch(e) {
                this.$message.error('Failed to load order');
                this.$router.push('/salev2/orders');
            } finally {
                this.loading = false;
            }
        },
        async fetchAvailableProducts() {
            try {
                const res = await axios.get('/salev2/api/products', { params: { status: 'AVAILABLE', search: this.productSearch, limit: 1000 } });
                this.availableProducts = res.data.data;
            } catch(e) {}
        },
        debouncedSearch: _.debounce(function() { this.fetchAvailableProducts(); }, 500),
        isProductSelected(id) {
            return !!(this.order && this.order.products && this.order.products.some(p => Number(p.id) === Number(id)));
        },
        toggleProductSelect(product) {
            if (this.isProductSelected(product.id)) {
                const idx = this.order.products.findIndex(p => Number(p.id) === Number(product.id));
                if (idx > -1) this.order.products.splice(idx, 1);
            } else {
                this.order.products.push({ ...product });
            }
        },
        removeProduct(index) {
            this.order.products.splice(index, 1);
        },
        async saveOrder() {
            this.submitting = true;
            try {
                // Deduplicate product list
                const seen = new Set();
                const cleanProducts = [];
                for (const p of this.order.products) {
                    const pid = Number(p.id);
                    if (pid && !seen.has(pid)) {
                        seen.add(pid);
                        cleanProducts.push(p);
                    }
                }
                this.order.products = cleanProducts;

                // Prepare payload
                const payload = {
                    ...this.order,
                    additional_amount: this.order.additional_amount || 0,
                    freeship_amount: this.order.freeship_amount || 0,
                    shipping_fee: this.order.is_freeship ? (Number(this.order.shipping_fee) || 0) : 0,
                    deposit_amount: this.order.deposit_amount || 0,
                    products: cleanProducts.map(p => Number(p.id)),
                    products_info: cleanProducts.map(p => ({ id: Number(p.id), price: p.price })),
                    total_amount: this.totalAmount,
                    final_amount: this.finalAmount,
                };
                await axios.post(`/salev2/api/order/${this.order.id}/update`, payload);
                this.$message.success('Order Updated');
                this.$router.push('/salev2/orders');
            } catch(e) {
                this.$message.error('Update failed');
            } finally {
                this.submitting = false;
            }
        },
        copyOrderInfo(order) {
            if (!order) return;
            const name = (order.name || '').trim();
            const phone = (order.phone || '').trim();
            const address = (order.address || '').trim();
            const text = `Gửi đến ${name}\nSđt ${phone}\nĐịa chỉ ${address}`;

            if (navigator.clipboard && window.isSecureContext) {
                navigator.clipboard.writeText(text).then(() => {
                    this.$message.success('Đã copy thông tin đơn!');
                }).catch(() => {
                    this.fallbackCopyText(text);
                });
            } else {
                this.fallbackCopyText(text);
            }
        },
        fallbackCopyText(text) {
            try {
                const textArea = document.createElement('textarea');
                textArea.value = text;
                textArea.style.position = 'fixed';
                textArea.style.left = '-999999px';
                textArea.style.top = '-999999px';
                document.body.appendChild(textArea);
                textArea.focus();
                textArea.select();
                const successful = document.execCommand('copy');
                textArea.remove();
                if (successful) {
                    this.$message.success('Đã copy thông tin đơn!');
                } else {
                    this.$message.error('Không thể copy thông tin đơn');
                }
            } catch (err) {
                this.$message.error('Không thể copy thông tin đơn: ' + err);
            }
        }
    }
}
</script>
