import View from '@/features/views/PaymentCheckout'
import Portal from '@/features/Portal'

export default function Page() {
  return <Portal kind="site"><View processing /></Portal>
}
