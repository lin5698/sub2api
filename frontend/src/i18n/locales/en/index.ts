import adminAccessKeys from './adminAccessKeys'
import affiliateGuard from './affiliateGuard'
import deviceGuard from './deviceGuard'
import localCaptcha from './localCaptcha'
import verificationRecords from './verificationRecords'
import { upstreamBalanceDialogEn as upstreamBalanceDialog } from '../upstreamBalanceDialog'
import { upstreamBalanceDisplayEn as upstreamBalanceDisplay } from '../upstreamBalanceDisplay'
import { upstreamBalancePageEn as upstreamBalancePage } from '../upstreamBalancePage'
import { en as cachePlan } from '../cachePlan'
import { en as cachePlanQuote } from '../cachePlanQuote'
import { en as cachePlanReduction } from '../cachePlanReduction'
import { en as cachePlanHistory } from '../cachePlanHistory'
import { en as cachePlanSimulation } from '../cachePlanSimulation'
import { en as cachePlanCustomer } from '../cachePlanCustomer'
import mcp from './mcp'
import portal from './portal'
import landing from './landing'
import common from './common'
import dashboard from './dashboard'
import usageCoverage from './usageCoverage'
import channelMonitorV2 from './channelMonitorV2'
import batchImage from './batchImage'
import mediaCanvas from './mediaCanvas'
import admin from './admin'
import misc from './misc'
import shop from './shop'
import help from './help'

export default {
  adminAccessKeys,
  affiliateGuard,
  deviceGuard,
  localCaptcha,
  verificationRecords,
  upstreamBalanceDialog,
  upstreamBalanceDisplay,
  upstreamBalancePage,
  cachePlan,
  cachePlanQuote,
  cachePlanReduction,
  cachePlanHistory,
  cachePlanSimulation,
  cachePlanCustomer,
  mcp,
  ...landing,
  ...common,
  ...dashboard,
  usageCoverage,
  ...channelMonitorV2,
  ...batchImage,
  mediaCanvas,
  admin,
  ...misc,
  ...shop,
  ...help,
  portal: { ...common.portal, ...portal },
}
