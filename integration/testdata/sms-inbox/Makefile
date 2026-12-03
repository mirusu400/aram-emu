# Run "make fixture" here with arm-none-eabi-gcc 16.1.0 from devkitARM and a
# sibling libwipi checkout at fce109db9c32580e9223b213e4237f6b3541d90a.
# The product tests use inbox.zip directly and do not require a C toolchain.
LIBWIPI_ROOT ?= ../../../../libwipi
PROFILE := ktf-samsung
INSTALL_PROFILE := aram-ktf
APP_AID := sms-inbox
APP_NAME := WIPI SMS inbox test
APP_SOURCES := main.c

include $(LIBWIPI_ROOT)/mk/application.mk

.PHONY: fixture
fixture: package
	cp $(APP_PACKAGE) inbox.zip
