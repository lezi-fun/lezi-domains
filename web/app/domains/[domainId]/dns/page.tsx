import { redirect } from 'next/navigation'

export default async function DnsBookmark({ params }: { params: Promise<{ domainId: string }> }) {
  const { domainId } = await params
  redirect('/domains?d=' + encodeURIComponent(domainId))
}
