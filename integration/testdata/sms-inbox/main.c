#include <wipi/wipi.h>

/* The KTF WIPI 1.x phone table supplies SHORTMSG open, close, and read at
 * slots 1, 3, and 4. All fields of the handset's packed MC_SmsData are bytes. */
typedef struct {
    M_Byte index, read;
    M_Char sender[12];
    M_Byte sender_length;
    M_Char body[256];
    M_Byte body_length, timestamp[7];
} SmsData;

extern M_Addr __wipi_ktf_table_mc_phn;
typedef M_Int32 (*SmsOpen)(const M_Char *, M_Int32);
typedef M_Int32 (*SmsRead)(M_Int32, SmsData *);
typedef M_Int32 (*SmsClose)(M_Int32);

static MC_GrpContext graphics;
static MC_GrpFrameBuffer screen;
static MC_GrpDisplayInfo display;
static MCTimer timer;
static SmsData message;
static M_Byte displayed;

static void draw(void)
{
    graphics.fg_pixel = MC_grpGetPixelFromRGB(18, 25, 34);
    MC_grpFillRect(screen, 0, 0, display.m_width, display.m_height, &graphics);
    graphics.fg_pixel = MC_grpGetPixelFromRGB(244, 245, 248);
    MC_grpDrawString(screen, 12, 18, "SMS INBOX", 9, &graphics);
    if (displayed) {
        MC_grpDrawString(screen, 12, 56, message.sender, message.sender_length, &graphics);
        MC_grpDrawString(screen, 12, 90, message.body, message.body_length, &graphics);
    } else {
        MC_grpDrawString(screen, 12, 90, "Waiting", 7, &graphics);
    }
    MC_grpFlushLcd(0, screen, 0, 0, display.m_width, display.m_height);
}

static void check_inbox(MCTimer *fired, void *parameter)
{
    const M_Addr *phone = (const M_Addr *)__wipi_ktf_table_mc_phn;
    M_Int32 fd = ((SmsOpen)phone[1])("SHORTMSG", 0);
    (void)fired;
    (void)parameter;
    if (fd > 0) {
        while (((SmsRead)phone[4])(fd, &message) == M_SUCCESS) {
            /* Read through to the most recent message. */
        }
        ((SmsClose)phone[3])(fd);
        if (displayed != message.index) {
            displayed = message.index;
            draw();
        }
    }
    MC_knlSetTimer(&timer, 160, 0);
}

void startClet(M_Int32 argc, M_Char *argv[])
{
    (void)argc;
    (void)argv;
    screen = MC_grpGetScreenFrameBuffer(0);
    MC_grpGetDisplayInfo(0, &display);
    MC_grpInitContext(&graphics);
    graphics.font = MC_grpGetFont(0, 16, 0);
    MC_knlDefTimer(&timer, check_inbox);
    MC_knlSetTimer(&timer, 160, 0);
    draw();
}

void destroyClet(void) { MC_knlUnsetTimer(&timer); }
void pauseClet(void) { MC_knlUnsetTimer(&timer); }
void resumeClet(void) { MC_knlSetTimer(&timer, 160, 0); }

void paintClet(M_Int32 x, M_Int32 y, M_Int32 width, M_Int32 height)
{
    (void)x;
    (void)y;
    (void)width;
    (void)height;
    draw();
}

void handleCletEvent(M_Int32 type, M_Int32 key, M_Int32 extra)
{
    (void)type;
    (void)key;
    (void)extra;
}
