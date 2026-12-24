"""Offline, deterministic artwork. Run with Python, Pillow and NumPy; not part of next build.
All maps are procedural illustrations, not photographs or ephemerides. The browser
translates the small baked strips; it never runs a noise filter, WebGL or a frame loop.
"""
from pathlib import Path
import numpy as np
from PIL import Image, ImageDraw

OUT = Path(__file__).resolve().parents[1] / 'public' / 'brand' / 'solar'
OUT.mkdir(parents=True, exist_ok=True)
N, W, H = 72, 512, 256
y, x = np.mgrid[0:H, 0:W] / np.array([H, W])[:, None, None]
TAU = np.pi * 2


def noise(nx, ny, seed, u=x, v=y):
    # Periodic in longitude, locally smooth at every scale.
    a = np.random.default_rng(seed).normal(0, .7, (ny + 2, nx))
    i, j = np.floor(u*nx), np.floor(np.clip(v, 0, 1)*ny)
    f, g = u*nx-i, np.clip(v,0,1)*ny-j
    f, g = f*f*(3-2*f), g*g*(3-2*g)
    i, j = i.astype(int) % nx, j.astype(int)
    k = (i+1) % nx
    return ((1-f)*a[j,i] + f*a[j,k])*(1-g) + ((1-f)*a[j+1,i] + f*a[j+1,k])*g


def field(seed, u=x, v=y):
    return sum(w*noise(4*2**n, 2*2**n, seed+n*11, u, v)
               for n,w in enumerate([.48,.28,.16,.09,.05,.03]))


def palette(values, shades):
    rgb = [tuple(bytes.fromhex(s)) for s in shades]
    return np.stack([np.interp(values, np.linspace(0,1,len(rgb)), np.array(rgb)[:,i])
                     for i in range(3)], -1)


def blend(a, b, t):
    t = np.clip(t, 0, 1)[...,None]
    return a*(1-t) + b*t


def oval(u,v,center,extent):
    return np.hypot(((u-center[0]+.5)%1-.5)/extent[0], (v-center[1])/extent[1])


def map_for(name):
    seed = list(spec).index(name)*79+8
    rough, detail = field(seed), noise(128, 64, seed+34)
    if name in ('jupiter', 'saturn', 'neptune', 'uranus', 'venus'):
        bend = .009*rough + .002*np.sin(TAU*(x*2+y*3))
        v = y + bend
        bands = (.30*np.sin(TAU*(v*6+.09*np.sin(v*TAU*2))) +
                 .13*np.sin(TAU*(v*13+.14)) + .07*np.sin(TAU*v*27))
        weather = noise(16,50,seed+82,x+.012*np.sin(TAU*v*4),v)
        colors,contrast = {
            'jupiter': (['875c4d','a77659','caa685','e1d4bd','f2e6d4'], .91),
            'saturn': (['977e68','b69d7b','d2b893','ead6b2','f1e3cb'], .68),
            'neptune': (['23416f','345a83','477a9d','629bb5','95b8c3'], .60),
            'uranus': (['689596','7caaab','97bdba','aacbc6','bdd5cc'], .40),
            'venus': (['93714f','be9870','d5bd99','e6d2ae','f0e3cd'], .50),
        }[name]
        m = palette(.56+contrast*(bands+.24*weather+.10*rough+.035*detail),colors)
        if name == 'jupiter':
            d = oval(x,y,(.60,.63),(.044,.045))
            rim = np.exp(-((d-.96)/.2)**2)*.66
            m = blend(m, np.array([238,201,163]), rim)
            m = blend(m, palette(.4+.15*np.sin(19*d)+.16*detail, ['995b45','b77858','d9a579']), (1-d)*6)
        return m
    if name == 'earth':
        # Coarse original land silhouettes, broken up at the coasts by low-frequency noise.
        coast = Image.new('L',(W,H))
        draw = ImageDraw.Draw(coast)
        outlines = [
          [(-167,66),(-137,70),(-104,76),(-81,70),(-60,54),(-75,44),(-81,31),(-95,19),(-82,8),(-100,16),(-110,26),(-121,34),(-126,51),(-152,59)],
          [(-81,12),(-61,11),(-49,1),(-35,-7),(-41,-23),(-58,-40),(-69,-54),(-74,-44),(-72,-19),(-81,-4)],
          [(-56,59),(-43,60),(-21,77),(-31,83),(-59,82),(-66,72)],
          [(-11,36),(-8,44),(4,53),(5,59),(22,72),(45,69),(64,74),(96,75),(126,72),(171,64),(177,54),(149,46),(134,35),(122,24),(109,18),(105,8),(96,15),(91,23),(78,8),(71,19),(60,25),(55,16),(43,13),(34,29),(30,38),(21,40),(12,43),(4,40)],
          [(-17,15),(-16,29),(-4,37),(14,33),(30,31),(43,13),(52,12),(45,1),(40,-15),(29,-34),(18,-34),(12,-17),(11,1),(-3,5)],
          [(112,-23),(115,-14),(130,-12),(141,-11),(153,-25),(147,-38),(128,-31),(115,-34)],
          [(47,-15),(51,-14),(49,-26),(44,-23)],[(95,4),(105,0),(116,-8),(109,-8)],[(131,-3),(147,-5),(151,-10),(138,-9)],
        ]
        for poly in outlines:
            draw.polygon([((u+180)/360*W,(90-v)/180*H) for u,v in poly],fill=255)
        xx = ((x+.022*rough)*W).astype(int)%W
        yy = np.clip((y+.015*field(70))*H,0,H-1).astype(int)
        land = np.asarray(coast)[yy,xx]/255
        water = palette(.49+.3*rough,['153447','1e5068','326d80','4a8590'])
        dry = np.exp(-((y-.36)/.095)**2)*.68
        surface = blend(water,palette(.38+.50*rough+dry,['344e45','566852','8d8960','bc9e71','d2ba8c']),land)
        clouds = field(58,x+.03*np.sin(TAU*(y*3+x)),y+.04*noise(7,9,80))
        cloud = np.clip((clouds-.025)*2.9,0,.91)
        polar = np.clip((abs(y-.5)-.385)*11+rough*.55,0,.94)
        return blend(surface,np.array([220,228,222]),np.maximum(cloud,polar))
    if name == 'sun':
        granules = noise(55,31,5) + .45*detail
        spot = np.exp(-oval(x,y,(.58,.46),(.015,.024))**2*3)
        return palette(.69+.24*rough+.11*granules-.40*spot,
                       ['ae6536','cf8c4c','edb56e','fad391','fff0bd'])
    tones = (['704839','a26143','bb8056','d69e72','e4b18a'] if name=='mars'
             else ['635e57','817c74','a49d90','c6bdad','d5ccbc'])
    return palette(.5+.79*rough+.075*detail,tones)


# Sprite dimensions chosen for the on-screen size, including common mobile GPU texture limits.
spec = {'mercury':(24,0), 'venus':(40,3), 'earth':(52,-21), 'mars':(36,-20),
        'jupiter':(80,-4), 'saturn':(64,-19), 'uranus':(40,-78), 'neptune':(40,-21), 'sun':(80,6)}


def sphere(size):
    b,a = (np.mgrid[:size,:size]+.5)/size*2-1
    return a,b,np.sqrt(np.maximum(0,1-a*a-b*b))


for body,(size,tilt) in spec.items():
    m = map_for(body)
    a,b,z = sphere(size)
    t = np.deg2rad(tilt)
    east, north = a*np.cos(t)+b*np.sin(t), a*np.sin(t)-b*np.cos(t)
    elev = np.deg2rad(8)
    lat = np.arcsin(np.clip(north*np.cos(elev)+z*np.sin(elev),-1,1))
    lng = np.arctan2(east,z*np.cos(elev)-north*np.sin(elev))
    vy = np.clip((.5-lat/np.pi)*H,0,H-1).astype(int)
    # A little limb falloff; all directional sunlight is on a *separate*, orbit-locked strip.
    limb = (.78+.22*z**.52 if body=='sun' else .87+.13*z**.46)[...,None]
    frames = []
    for i in range(N):
        u = ((lng/TAU+i/N+.5)%1)*W
        ui = u.astype(int)
        tex = blend(m[vy,ui],m[vy,(ui+1)%W],u-ui)
        frames.append(np.uint8(np.clip(tex*limb,0,255)))
    Image.fromarray(np.hstack(frames)).save(OUT/f'{body}.webp',quality=79,method=6)

# Orthographic lighting at each orbit angle. The lower half of the inclined
# orbit is nearer the observer: it shows a crescent, not a studio highlight.
a,b,z = sphere(64)
t, inclination = np.deg2rad(-17), .53
frames = []
for i in range(N):
    s,c = np.sin(TAU*i/N),np.cos(TAU*i/N)
    lx = -c*np.cos(t)+s*inclination*np.sin(t)
    ly = -c*np.sin(t)-s*inclination*np.cos(t)
    lz = -s*np.sqrt(1-inclination**2)
    mu = a*lx+b*ly+z*lz
    light = .27 + .73*np.maximum(0,mu)**.55
    rgba = np.empty((*a.shape,4),np.uint8)
    rgba[:,:,:3] = [8,12,21]
    rgba[:,:,3] = np.uint8((1-light)*255)
    frames.append(rgba)
Image.fromarray(np.hstack(frames)).save(OUT/'daylight.webp',lossless=True,method=6)
