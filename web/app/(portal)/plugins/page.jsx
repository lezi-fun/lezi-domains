import PluginCenter from '@/features/views/AdminPlugins'
import Portal from '@/features/Portal'

export default function Page() {
  return <Portal kind="account"><PluginCenter personal /></Portal>
}
