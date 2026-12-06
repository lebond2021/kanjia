package com.lebond2021.kanjia.discover

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class ScannerTest {

    @Test
    fun aSlash24GivesEveryHostButTheNetworkAndBroadcast() {
        val hosts = Scanner.hostsFor(listOf(192, 168, 50, 20), 24)
        assertEquals(254, hosts.size)
        assertEquals("192.168.50.1", hosts.first())
        assertEquals("192.168.50.254", hosts.last())
    }

    @Test
    fun aWiderPrefixIsNarrowedToOneSlash24() {
        // /16 would mean 65k probes; a home LAN only needs the /24 we are on.
        assertEquals(Scanner.hostsFor(listOf(10, 1, 2, 3), 24), Scanner.hostsFor(listOf(10, 1, 2, 3), 16))
    }

    @Test
    fun aSmallSubnetKeepsItsBounds() {
        assertEquals(listOf("10.0.0.5", "10.0.0.6"), Scanner.hostsFor(listOf(10, 0, 0, 5), 30))
    }

    @Test
    fun aBrokenAddressListIsIgnored() {
        assertTrue(Scanner.hostsFor(listOf(192, 168), 24).isEmpty())
    }

    @Test
    fun thePortMatchesTheServerDefault() {
        assertEquals(8600, Scanner.PORT)
    }
}
