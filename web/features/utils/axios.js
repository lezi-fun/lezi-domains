import axios from 'axios'
import { sessionExpired } from '@/lib/api'

const client = axios.create({ timeout: 15000 })

client.interceptors.request.use(config => {
  const token = localStorage.getItem('token')
  if (token) config.headers.Authorization = 'Bearer ' + token
  config.headers['Accept-Language'] = document.documentElement.lang
  return config
})

client.interceptors.response.use(response => response, error => {
  const token = localStorage.getItem('token')
  if (error.response?.status === 401 && token && error.config?.headers.Authorization === 'Bearer ' + token) {
    localStorage.removeItem('token')
    window.dispatchEvent(new Event(sessionExpired))
  }
  return Promise.reject(error)
})

export default client
